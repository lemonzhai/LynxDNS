package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	xlog "github.com/lynxdns/lynxdns-core/internal/log"
	"github.com/lynxdns/lynxdns-core/internal/rules"
)

type csvRulesFile struct {
	CSV string `json:"csv"`
}

func (s *Server) handleExportRules(out http.ResponseWriter, r *http.Request) {
	out.Header().Set("Cache-Control", "no-store")
	switch r.URL.Query().Get("format") {
	case "", "json":
		writeOK(out, s.ruleEngine.ExportRules())
	case "csv":
		bundle := s.ruleEngine.ExportRules()
		text, err := rules.EncodeCSV(bundle.Rules, r.URL.Query().Get("lang") == "zh-CN")
		if err != nil {
			writeError(out, http.StatusInternalServerError, "无法导出规则")
			return
		}
		writeOK(out, csvRulesFile{CSV: text})
	default:
		writeError(out, http.StatusBadRequest, "不支持此规则文件格式")
	}
}

func (s *Server) handleImportRules(out http.ResponseWriter, r *http.Request) {
	var bundle rules.RuleBundle
	var table csvRulesFile
	var input any = &bundle
	format := r.URL.Query().Get("format")
	switch format {
	case "", "json":
	case "csv":
		input = &table
	default:
		writeError(out, http.StatusBadRequest, "不支持此规则文件格式")
		return
	}
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	err := decoder.Decode(input)
	valid := err == nil
	if valid {
		err = decoder.Decode(new(json.RawMessage))
		valid = errors.Is(err, io.EOF)
	}
	if !valid {
		var limit *http.MaxBytesError
		if errors.As(err, &limit) {
			writeError(out, http.StatusRequestEntityTooLarge, "规则文件超过请求大小限制")
		} else {
			writeError(out, http.StatusBadRequest, "规则文件格式无效")
		}
		return
	}
	entries := bundle.Rules
	if format == "csv" {
		entries, err = rules.DecodeCSV(table.CSV)
		if err != nil {
			writeRuleImportError(out, err)
			return
		}
	} else {
		if bundle.Version != rules.RuleBundleVersion {
			writeError(out, http.StatusBadRequest, "不支持此规则文件版本")
			return
		}
		if entries == nil {
			writeError(out, http.StatusBadRequest, "规则文件缺少规则列表")
			return
		}
	}

	result, err := s.ruleEngine.ImportRules(entries)
	if err != nil {
		writeRuleImportError(out, err)
		return
	}
	writeOK(out, result)
}

func writeRuleImportError(out http.ResponseWriter, err error) {
	var issue *rules.ImportRuleError
	if errors.As(err, &issue) {
		writeJSON(out, http.StatusBadRequest, APIResponse{Code: http.StatusBadRequest, Message: "导入规则有误", Data: issue})
		return
	}
	xlog.Warn("could not save imported rules: %v", err)
	writeError(out, http.StatusInternalServerError, "无法保存导入的规则")
}
