package geodata

import (
	"fmt"
	"net/netip"
	"strings"
	"unicode/utf8"

	"google.golang.org/protobuf/encoding/protowire"
)

// GeoSite and GeoIP both contain a repeated category with a name (1)
// and records (2). Walk the backing bytes without allocating a field
// descriptor for each of the hundreds of thousands of records.
type wireReader []byte

func (r *wireReader) next() (protowire.Number, protowire.Type, []byte, error) {
	number, typ, n := protowire.ConsumeTag(*r)
	if n < 0 || !number.IsValid() {
		return 0, 0, nil, fmt.Errorf("invalid protobuf tag")
	}
	data := (*r)[n:]
	var value []byte
	if typ == protowire.BytesType {
		value, n = protowire.ConsumeBytes(data)
	} else {
		n = protowire.ConsumeFieldValue(number, typ, data)
		if n >= 0 {
			value = data[:n]
		}
	}
	if n < 0 {
		return 0, 0, nil, protowire.ParseError(n)
	}
	*r = data[n:]
	return number, typ, value, nil
}

// Known list fields must contain messages. Unknown fields (including
// attributes on a domain) are skipped according to their wire type.
func walkCategories(data wireReader, visit func(name string, records wireReader, count int) error) error {
	for len(data) != 0 {
		field, typ, entry, err := data.next()
		if err != nil {
			return err
		}
		if field != 1 {
			continue
		}
		if typ != protowire.BytesType {
			return fmt.Errorf("invalid category message")
		}
		// Field order is arbitrary. Count first so the large domain maps
		// can be sized once, even if the category name appears last.
		var name string
		var count int
		for fields := wireReader(entry); len(fields) != 0; {
			k, kind, value, err := fields.next()
			if err != nil {
				return err
			}
			switch k {
			case 1:
				if kind != protowire.BytesType || !utf8.Valid(value) {
					return fmt.Errorf("invalid category name")
				}
				name = string(value)
			case 2:
				if kind != protowire.BytesType || len(value) == 0 {
					return fmt.Errorf("invalid category record")
				}
				count++
			}
		}
		if strings.TrimSpace(name) == "" {
			return fmt.Errorf("empty category name")
		}
		if err := visit(name, entry, count); err != nil {
			return fmt.Errorf("category %q: %w", name, err)
		}
	}
	return nil
}

// A Domain encodes its type as field 1 and name as field 2. A CIDR
// uses the opposite order (IP bytes first, then the prefix length).
func recordFields(record wireReader, bytesField protowire.Number) ([]byte, uint64, error) {
	var raw []byte
	var number uint64
	for len(record) > 0 {
		k, typ, value, err := record.next()
		if err != nil {
			return nil, 0, err
		}
		if k != 1 && k != 2 {
			continue
		}
		if k == bytesField {
			if typ != protowire.BytesType {
				return nil, 0, fmt.Errorf("invalid bytes field")
			}
			raw = value
		} else {
			if typ != protowire.VarintType {
				return nil, 0, fmt.Errorf("invalid numeric field")
			}
			number, _ = protowire.ConsumeVarint(value)
		}
	}
	if len(raw) == 0 {
		return nil, 0, fmt.Errorf("missing domain or IP")
	}
	return raw, number, nil
}

func isProtobuf(data []byte) bool {
	// A valid populated list has a length-delimited field 2 (0x12).
	// A leading newline by itself also occurs in ordinary text lists.
	if !utf8.Valid(data) {
		return true
	}
	for _, b := range data {
		if b < 0x20 && b != '\n' && b != '\r' && b != '\t' {
			return true
		}
	}
	return false
}

// GeoIP contributes validation and counts only. Avoid formatting every
// address as a string only to parse the CIDR again and discard it.
func countGeoIP(data []byte) (int, int, error) {
	categories := make(map[string]struct{})
	total := 0
	if isProtobuf(data) {
		err := walkCategories(data, func(key string, entries wireReader, count int) error {
			for len(entries) > 0 {
				field, _, record, err := entries.next()
				if err != nil {
					return err
				}
				if field != 2 {
					continue
				}
				ip, bits, err := recordFields(record, 1)
				if err != nil {
					return err
				}
				if (len(ip) != 4 && len(ip) != 16) || bits > uint64(len(ip)*8) {
					return fmt.Errorf("invalid CIDR (%d bytes, prefix %d)", len(ip), bits)
				}
			}
			if count > 0 {
				categories[key] = struct{}{}
				total += count
			}
			return nil
		})
		return len(categories), total, err
	}
	var category string
	for line := range strings.Lines(string(data)) {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if !strings.Contains(line, "/") {
			category = line
			continue
		}
		if category == "" {
			return 0, 0, fmt.Errorf("GeoIP entry without a category")
		}
		if _, err := netip.ParsePrefix(line); err != nil {
			return 0, 0, fmt.Errorf("invalid GeoIP CIDR: %w", err)
		}
		categories[category] = struct{}{}
		total++
	}
	return len(categories), total, nil
}
