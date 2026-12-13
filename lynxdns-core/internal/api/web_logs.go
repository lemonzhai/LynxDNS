package api

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/lynxdns/lynxdns-core/internal/resolver"
	"github.com/lynxdns/lynxdns-core/internal/storage"
)

type logRow struct {
	Timestamp time.Time `json:"timestamp"`
	Level     string    `json:"level"`
	Message   string    `json:"message"`
}

func tailLog(path string, cutoff time.Time) ([]logRow, error) {
	if path == "" {
		return nil, nil
	}
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, errors.New("not a regular file")
	}
	start := max(0, st.Size()-(512<<10))
	if _, err = f.Seek(start, io.SeekStart); err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(f, 512<<10))
	if err != nil {
		return nil, err
	}
	if start > 0 {
		_, data, _ = bytes.Cut(data, []byte{'\n'})
	}
	rows := make([]logRow, 0)
	for _, raw := range bytes.Split(data, []byte{'\n'}) {
		line := string(raw)
		i := strings.IndexByte(line, ']')
		if i < 2 || line[0] != '[' || len(line) < i+4 {
			continue
		}
		level, msg, _ := strings.Cut(strings.TrimPrefix(line[i+1:], " "), " ")
		switch level {
		case "DEBUG", "INFO", "WARN", "ERROR":
		default:
			continue
		}
		if level == "INFO" && resolver.IsQueryLogMessage(msg) {
			continue
		}
		stamp, err := time.Parse(time.RFC3339Nano, line[1:i])
		if err != nil {
			stamp, err = time.ParseInLocation("2006-01-02 15:04:05", line[1:i], time.Local)
		}
		if err != nil || stamp.Before(cutoff) {
			continue
		}
		rows = append(rows, logRow{stamp, level, strings.ToValidUTF8(msg, "�")})
	}
	return rows, nil
}
func (w *WebServer) getLogs(out http.ResponseWriter, r *http.Request) {
	cfg := w.api.cfg.Get().Log
	cutoff := time.Time{}
	if cfg.RetentionSeconds > 0 {
		cutoff = time.Now().Add(-time.Duration(cfg.RetentionSeconds) * time.Second)
	}
	if bytes, err := os.ReadFile(filepath.Join(w.stateDir, "logs-cleared")); err == nil {
		if stamp, err := time.Parse(time.RFC3339, string(bytes)); err == nil && stamp.After(cutoff) {
			cutoff = stamp
		}
	}
	rows := make([]logRow, 0)
	if cfg.File != "" {
		for _, path := range []string{cfg.File + ".1", cfg.File} {
			part, err := tailLog(path, cutoff)
			if err != nil {
				writeError(out, 503, "无法读取运行日志")
				return
			}
			rows = append(rows, part...)
		}
	}
	level := r.URL.Query().Get("level")
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	if offset < 0 {
		writeError(out, 400, "无效的分页")
		return
	}
	if level != "" {
		filtered := rows[:0]
		for _, row := range rows {
			if row.Level == level {
				filtered = append(filtered, row)
			}
		}
		rows = filtered
	}
	end := max(0, len(rows)-offset)
	start := max(0, end-300)
	writeOK(out, map[string]any{"entries": rows[start:end], "more": start > 0, "file_enabled": cfg.File != ""})
}
func (w *WebServer) clearLogs(out http.ResponseWriter, r *http.Request) {
	if err := os.MkdirAll(w.stateDir, 0700); err != nil {
		writeError(out, 500, "无法保存日志清除记录")
		return
	}
	// The console hides previous records without truncating an active rotating file.
	if err := storage.WriteFile(filepath.Join(w.stateDir, "logs-cleared"), []byte(time.Now().Truncate(time.Second).Add(time.Second).Format(time.RFC3339))); err != nil {
		writeError(out, 500, "无法保存日志清除记录")
		return
	}
	writeOK(out, nil)
}
