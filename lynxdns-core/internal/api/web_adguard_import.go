package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/lynxdns/lynxdns-core/internal/config"
)

const maxAdGuardPreviewJSONBytes = 2*config.MaxAdGuardImportBytes + 1024

func (w *WebServer) previewAdGuard(out http.ResponseWriter, r *http.Request) {
	var in struct {
		YAML string `json:"yaml"`
	}
	r.Body = http.MaxBytesReader(out, r.Body, maxAdGuardPreviewJSONBytes)
	data, err := io.ReadAll(r.Body)
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		writeError(out, http.StatusRequestEntityTooLarge, "迁移配置超过大小限制")
		return
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err != nil || decoder.Decode(&in) != nil || decoder.Decode(new(any)) != io.EOF {
		writeError(out, http.StatusBadRequest, "无效的迁移配置")
		return
	}
	if len(in.YAML) > config.MaxAdGuardImportBytes {
		writeError(out, http.StatusRequestEntityTooLarge, "AdGuard Home 配置超过 2 MiB")
		return
	}
	plan, err := config.PreviewAdGuard(strings.NewReader(in.YAML))
	if err != nil {
		writeError(out, http.StatusBadRequest, err.Error())
		return
	}
	writeOK(out, plan)
}
