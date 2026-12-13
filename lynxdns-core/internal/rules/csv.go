package rules

import (
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

var csvColumns = [...]struct{ key, label string }{
	{"domain", "域名模式"},
	{"type", "动作"},
	{"target", "目标"},
	{"enabled", "启用"},
	{"ttl", "TTL（秒）"},
}

var csvActionLabels = map[RuleType]string{
	TypeBlock:    "拦截",
	TypeAllow:    "放行",
	TypeDomestic: "国内 DNS",
	TypeRemote:   "远程 DNS",
	TypeRedirect: "重定向",
}

func EncodeCSV(entries []BundleRule, chinese bool) (string, error) {
	var text strings.Builder
	text.WriteRune('\uFEFF')
	writer := csv.NewWriter(&text)
	writer.UseCRLF = true
	header := make([]string, 0, len(csvColumns))
	for _, col := range csvColumns {
		if chinese {
			header = append(header, col.label)
		} else {
			header = append(header, col.key)
		}
	}
	if err := writer.Write(header); err != nil {
		return "", err
	}
	for _, entry := range entries {
		domain := entry.Domain
		if spreadsheetFormula(domain) {
			domain = "'" + domain
		}
		kind := string(entry.Type)
		enabled := entry.Enabled == nil || *entry.Enabled
		enabledText := strconv.FormatBool(enabled)
		if chinese {
			kind = csvActionLabels[entry.Type]
			enabledText = "停用"
			if enabled {
				enabledText = "启用"
			}
		}
		ttl := ""
		if entry.TTL != nil {
			ttl = strconv.FormatUint(uint64(*entry.TTL), 10)
		}
		if err := writer.Write([]string{domain, kind, entry.Target, enabledText, ttl}); err != nil {
			return "", err
		}
	}
	writer.Flush()
	return text.String(), writer.Error()
}

func DecodeCSV(text string) ([]BundleRule, error) {
	reader := csv.NewReader(strings.NewReader(strings.TrimPrefix(text, "\uFEFF")))
	header, err := reader.Read()
	if err != nil {
		return nil, csvReadError(err)
	}
	line, _ := reader.FieldPos(0)
	columns := make(map[string]int, len(header))
	for index, raw := range header {
		name := strings.TrimSpace(raw)
		key := ""
		for _, col := range csvColumns {
			if strings.EqualFold(name, col.key) || strings.EqualFold(name, col.label) {
				key = col.key
				break
			}
		}
		if _, exists := columns[key]; key == "" || exists {
			return nil, &ImportRuleError{Line: line, Reason: fmt.Sprintf("无法识别或重复的列 %q", name)}
		}
		columns[key] = index
	}
	_, hasDomain := columns["domain"]
	_, hasAction := columns["type"]
	if !hasDomain || !hasAction {
		return nil, &ImportRuleError{Line: line, Reason: "CSV 表头必须包含域名模式和动作"}
	}

	var entries []BundleRule
	for {
		cells, err := reader.Read()
		if errors.Is(err, io.EOF) {
			return entries, nil
		}
		if err != nil {
			return nil, csvReadError(err)
		}
		if !slices.ContainsFunc(cells, func(value string) bool { return strings.TrimSpace(value) != "" }) {
			continue
		}
		line, _ := reader.FieldPos(0)
		cell := func(key string) string {
			if index, exists := columns[key]; exists {
				return strings.TrimSpace(cells[index])
			}
			return ""
		}
		domain := cell("domain")
		if raw, escaped := strings.CutPrefix(domain, "'"); escaped && spreadsheetFormula(raw) {
			domain = raw
		}
		typeText := cell("type")
		kind := RuleType(strings.ToLower(typeText))
		for action, label := range csvActionLabels {
			if typeText == label {
				kind = action
				break
			}
		}
		entry := BundleRule{Domain: domain, Type: kind, Target: cell("target"), sourceLine: line}
		switch strings.ToLower(cell("enabled")) {
		case "":
		case "true", "1", "启用":
			entry.Enabled = boolPtr(true)
		case "false", "0", "停用":
			entry.Enabled = boolPtr(false)
		default:
			return nil, &ImportRuleError{Index: len(entries) + 1, Line: line, Reason: "启用列必须填写启用、停用、true、false、1 或 0"}
		}
		if ttl := cell("ttl"); ttl != "" {
			value, err := strconv.ParseUint(ttl, 10, 31)
			if err != nil {
				return nil, &ImportRuleError{Index: len(entries) + 1, Line: line, Reason: "TTL 必须是 0 到 2147483647 之间的整数"}
			}
			seconds := uint32(value)
			entry.TTL = &seconds
		}
		entries = append(entries, entry)
	}
}

func csvReadError(err error) *ImportRuleError {
	var parseErr *csv.ParseError
	if errors.As(err, &parseErr) {
		return &ImportRuleError{Line: parseErr.StartLine, Reason: "CSV 列数或引号格式有误"}
	}
	return &ImportRuleError{Reason: "CSV 文件缺少表头"}
}

// Prefix formula-like domains so the spreadsheet treats them as text.
func spreadsheetFormula(value string) bool {
	value = strings.TrimLeftFunc(value, unicode.IsSpace)
	return value != "" && strings.ContainsRune("=+-@", rune(value[0]))
}
