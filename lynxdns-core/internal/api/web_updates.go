package api

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/lynxdns/lynxdns-core/internal/programupdate"
)

func (w *WebServer) SetUpdates(s programupdate.Service) { w.updates = s }
func (w *WebServer) updateRoutes(r chi.Router) {
	r.Get("/updates", func(out http.ResponseWriter, r *http.Request) {
		_, err := w.updates.Settings()
		reason := ""
		if err != nil {
			reason = err.Error()
		}
		latest, e := w.updates.Latest()
		var last *programupdate.Job
		if e == nil {
			last = &latest
		}
		writeOK(out, map[string]any{"current": w.api.version, "platform": w.updates.Platform(), "enabled": err == nil, "reason": reason, "rollback": err == nil && w.updates.RollbackAvailable(), "latest": last})
	})
	r.Post("/updates/check", func(out http.ResponseWriter, r *http.Request) {
		rel, available, err := w.updates.Check()
		if err != nil {
			writeError(out, 503, err.Error())
			return
		}
		w.mu.Lock()
		w.updateOffer = rel
		w.updateOfferAt = time.Now()
		w.mu.Unlock()
		writeOK(out, map[string]any{"release": rel, "available": available})
	})
	r.Get("/updates/history", func(out http.ResponseWriter, r *http.Request) { writeOK(out, w.updates.History()) })
	r.Get("/updates/jobs/{id}", func(out http.ResponseWriter, r *http.Request) {
		j, err := w.updates.Read(chi.URLParam(r, "id"))
		if err != nil {
			writeError(out, 404, "未找到升级任务")
			return
		}
		writeOK(out, j)
	})
	r.Post("/updates/jobs", func(out http.ResponseWriter, r *http.Request) {
		_, session, ok := w.session(r)
		if !ok || time.Since(session.verified) >= reauthTTL {
			writeError(out, 403, "请重新验证管理员密码")
			return
		}
		var in struct {
			Action  string `json:"action"`
			Version string `json:"version"`
			Build   string `json:"build"`
		}
		dec := json.NewDecoder(r.Body)
		dec.DisallowUnknownFields()
		if dec.Decode(&in) != nil {
			writeError(out, 400, "无效的更新请求")
			return
		}
		if in.Action == "update" {
			w.mu.Lock()
			valid := time.Since(w.updateOfferAt) < 10*time.Minute && in.Version == w.updateOffer.Version && in.Build == w.updateOffer.Build
			w.mu.Unlock()
			if !valid {
				writeError(out, 409, "发行版本已失效，请重新检查更新")
				return
			}
		}
		tmp := make([]byte, 16)
		if _, err := rand.Read(tmp); err != nil {
			writeError(out, 500, "无法创建更新任务")
			return
		}
		j, err := w.updates.Start(hex.EncodeToString(tmp), in.Action, in.Version, in.Build)
		if err != nil {
			writeError(out, 409, err.Error())
			return
		}
		writeOK(out, j)
	})
}
