package filters

import (
	"cmp"
	"hash/maphash"
	"slices"
	"strings"
	"sync/atomic"
)

const plainBucketCount = 256

var plainSeed = maphash.MakeSeed()

func plainBucketFor(name string) uint8 { return uint8(maphash.String(plainSeed, name)) }

// A negative line is an exception. Keeping the line in the index preserves
// the existing precedence for two matching suffixes from the same source.
type plainRow struct {
	offset uint32
	line   int32
	size   uint8
}

type plainSourceBucket struct {
	names string
	rows  []plainRow
}

func (b *plainSourceBucket) name(row plainRow) string {
	return b.names[row.offset : row.offset+uint32(row.size)]
}

type plainSource struct {
	buckets [plainBucketCount]*plainSourceBucket
	count   int
}

func (r *RuleSet) reusePlainFrom(previous *RuleSet) {
	if r.plain == nil || previous == nil || previous.plain == nil {
		return
	}
	for i, bucket := range r.plain.buckets {
		if old := previous.plain.buckets[i]; bucket != nil && old != nil && equalSourceBuckets(bucket, old) {
			r.plain.buckets[i] = old
		}
	}
}

func equalSourceBuckets(a, b *plainSourceBucket) bool {
	return a == b || a.names == b.names && slices.Equal(a.rows, b.rows)
}

type plainBuilder struct {
	buckets [plainBucketCount]struct {
		names strings.Builder
		rows  []plainRow
	}
	count int
}

func (b *plainBuilder) add(entry ruleEntry) {
	bucket := &b.buckets[plainBucketFor(entry.key)]
	line := int32(entry.rule.line)
	if entry.rule.allow {
		line = -line
	}
	bucket.rows = append(bucket.rows, plainRow{offset: uint32(bucket.names.Len()), size: uint8(len(entry.key)), line: line})
	bucket.names.WriteString(entry.key)
	b.count++
}

func (b *plainBuilder) finish() *plainSource {
	index := new(plainSource)
	for i := range b.buckets {
		input := &b.buckets[i]
		if len(input.rows) == 0 {
			continue
		}
		bucket := &plainSourceBucket{names: input.names.String(), rows: input.rows}
		slices.SortFunc(bucket.rows, func(a, b plainRow) int {
			if order := strings.Compare(bucket.name(a), bucket.name(b)); order != 0 {
				return order
			}
			if a.line < 0 && b.line < 0 {
				return cmp.Compare(b.line, a.line)
			}
			return cmp.Compare(a.line, b.line)
		})
		bucket.rows = slices.CompactFunc(bucket.rows, func(a, b plainRow) bool {
			return (a.line < 0) == (b.line < 0) && bucket.name(a) == bucket.name(b)
		})
		index.buckets[i] = bucket
		index.count += len(bucket.rows)
	}
	return index
}

type plainOwner struct {
	line int32
	next uint32 // One-based index in sharedPlainBucket.other.
	list uint8
}

type plainMember struct {
	list   uint8
	bucket *plainSourceBucket
}

// sharedPlainBucket has one full-domain key regardless of how many sources
// or rule polarities own it. An unchanged bucket is shared across snapshots.
type sharedPlainBucket struct {
	members []plainMember
	keys    map[string]plainOwner
	other   []plainOwner
}

func (l *liveLists) buildPlain(previous *liveLists) {
	if l.threat != nil {
		var prior *liveLists
		if previous != nil {
			prior = previous.threat
		}
		l.threat.buildPlain(prior)
	}
	if l.adult != nil {
		var prior *liveLists
		if previous != nil {
			prior = previous.adult
		}
		l.adult.buildPlain(prior)
	}
	streamedBuild.Lock()
	defer streamedBuild.Unlock()
	var members [plainBucketCount][]plainMember
	l.plainOnly = len(l.lists) > 0
	for i, list := range l.lists {
		l.addressRules = l.addressRules || list.rules.canMatchAddress()
		if len(list.rules.rules) != 0 {
			l.plainOnly = false
		}
		if list.rules.plain == nil || list.rules.plain.count == 0 {
			continue
		}
		if list.kind == Allow {
			l.plainAllow = true
		} else {
			l.plainBlock = true
		}
		for bucket, source := range list.rules.plain.buckets {
			if source != nil {
				members[bucket] = append(members[bucket], plainMember{list: uint8(i), bucket: source})
			}
		}
	}
	for i, sources := range members {
		if len(sources) == 0 {
			continue
		}
		var bucket *sharedPlainBucket
		if previous != nil {
			bucket = previous.plain[i]
		}
		if bucket == nil || !slices.EqualFunc(bucket.members, sources, samePlainMember) {
			bucket = mergePlainBucket(sources)
		}
		l.plain[i] = bucket
		l.plainKeys += len(bucket.keys)
		l.plainBytes += bucket.estimatedBytes()
	}
}

type plainMemoSlot struct {
	result atomic.Pointer[plainMemoResult]
	seen   atomic.Uint64
}

type plainMemoResult struct {
	name  string
	value Decision
}

// In the ordinary-only case a verdict cannot depend on RR type, client or
// time. Memoize repeated names inside that exact immutable generation.
func (l *liveLists) decidePlain(name string) Decision {
	hash := maphash.String(plainSeed, name)
	slot := &l.plainMemo[uint8(hash)]
	if hit := slot.result.Load(); hit != nil && hit.name == name {
		return hit.value
	}
	var allowed, matched ruleMatch
	for suffix, bucketID := name, uint8(hash); suffix != ""; {
		if bucket := l.plain[bucketID]; bucket != nil {
			owner, ok := bucket.keys[suffix]
			for ok {
				list := l.lists[owner.list]
				candidate := ruleMatch{plain: suffix, plainLine: owner.line, group: int(owner.list), kind: "subscription", name: list.name}
				if list.kind == Allow {
					if candidate.precedes(allowed) {
						allowed = candidate
					}
				} else if candidate.precedes(matched) {
					matched = candidate
				}
				if owner.next == 0 {
					break
				}
				owner = bucket.other[owner.next-1]
			}
		}
		_, suffix, _ = strings.Cut(suffix, ".")
		bucketID = plainBucketFor(suffix)
	}
	result := Decision{Action: ActionNone}
	if allowed.valid() {
		result = allowed.decision(ActionAllow, false)
	} else if matched.valid() {
		action := ActionBlock
		if matched.exception() {
			action = ActionAllow
		}
		result = matched.decision(action, false)
	}
	if slot.seen.Swap(hash) == hash {
		slot.result.Store(&plainMemoResult{name: name, value: result})
	}
	return result
}

func samePlainMember(a, b plainMember) bool {
	return a.list == b.list && equalSourceBuckets(a.bucket, b.bucket)
}

func mergePlainBucket(sources []plainMember) *sharedPlainBucket {
	// The largest source is a better lower bound when many lists overlap.
	capacity := 0
	for _, source := range sources {
		capacity = max(capacity, len(source.bucket.rows))
	}
	bucket := &sharedPlainBucket{members: sources, keys: make(map[string]plainOwner, capacity)}
	for _, source := range sources {
		for _, row := range source.bucket.rows {
			name := source.bucket.name(row)
			owner := plainOwner{line: row.line, list: source.list}
			if prev, exists := bucket.keys[name]; exists {
				bucket.other = append(bucket.other, prev)
				owner.next = uint32(len(bucket.other))
			}
			bucket.keys[name] = owner
		}
	}
	return bucket
}

func (b *sharedPlainBucket) estimatedBytes() int64 {
	// Allow for hash table key/value storage, load factor and control bytes.
	bytes := int64(len(b.keys))*48 + int64(cap(b.other))*12
	for _, member := range b.members {
		bytes += int64(len(member.bucket.names)) + int64(cap(member.bucket.rows))*12
	}
	return bytes
}

func (l *liveLists) appendPlain(matches []ruleMatch, name string, kind Kind) []ruleMatch {
	for name != "" {
		if bucket := l.plain[plainBucketFor(name)]; bucket != nil {
			owner, ok := bucket.keys[name]
			for ok {
				list := l.lists[owner.list]
				if list.kind == kind {
					matches = append(matches, ruleMatch{plain: name, plainLine: owner.line,
						group: int(owner.list) + 1, kind: "subscription", name: list.name})
				}
				if owner.next == 0 {
					break
				}
				owner = bucket.other[owner.next-1]
			}
		}
		_, name, _ = strings.Cut(name, ".")
	}
	return matches
}
