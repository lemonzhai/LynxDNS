package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/lynxdns/lynxdns-core/internal/filters"
	"github.com/lynxdns/lynxdns-core/internal/updater"
)

const legacyFilterID = "builtin-ad-filter"

func (w *WebServer) routesFilterLists(r chi.Router) {
	r.Route("/geo/filter-lists", func(r chi.Router) {
		r.Get("/", w.getFilterLists)
		r.Post("/", w.saveFilterList)
		r.Put("/{id}", w.saveFilterList)
		r.Delete("/{id}", w.deleteFilterList)
		r.Post("/refresh", w.refreshFilterLists)
	})
}

func (w *WebServer) filterStore(out http.ResponseWriter) *filters.Store {
	if w.api != nil && w.api.geoMgr != nil {
		if store := w.api.geoMgr.FilterLists(); store != nil {
			return store
		}
	}
	writeError(out, http.StatusServiceUnavailable, "过滤清单存储不可用")
	return nil
}

func (w *WebServer) getFilterLists(out http.ResponseWriter, r *http.Request) {
	store := w.filterStore(out)
	if store == nil {
		return
	}
	_, session, _ := w.session(r)
	cfg := w.api.cfg.Get()
	sources, usage := store.Status()
	result := map[string]any{
		"sources": sources, "usage": usage, "can_configure": !session.observer,
		"update_interval_hours": cfg.Geo.FilterUpdateHours(),
		"filter_paused":         cfg.Advanced.Protection.Paused(time.Now()),
	}
	if !cfg.Advanced.Protection.Disabled && cfg.Advanced.Protection.PausedUntil > 0 {
		result["paused_until"] = cfg.Advanced.Protection.PausedUntil
	}
	if cfg.Geo.AdFilterURL == "" && len(cfg.Geo.AdFilterBackupURL) == 0 {
		writeOK(out, result)
		return
	}
	status := w.api.geoMgr.GetAdFilterStatus()
	var updated *time.Time
	if status.Loaded {
		updated = &status.LastUpdate
	}
	updating, failure := false, ""
	var percent *int
	phase := ""
	if progress := w.api.geoMgr.GetProgress("ad_filter"); progress != nil {
		phase = progress.Status
		switch progress.Status {
		case "pending", "downloading", "loading":
			updating = true
		case "failed":
			failure = "download_failed"
		}
		if progress.Status == "completed" || progress.Status == "loading" || (progress.Status == "downloading" && progress.Total > 0) {
			value := min(100, max(0, progress.Percent))
			percent = &value
		}
	}
	result["builtin"] = map[string]any{
		"enabled":     cfg.BuiltinAdFilterEnabled(),
		"active":      cfg.BuiltinAdFilterEnabled() && status.Loaded,
		"url":         cfg.Geo.AdFilterURL,
		"backup_urls": cfg.Geo.AdFilterBackupURL,
		"rule_count":  status.RuleCount,
		"updated_at":  updated,
		"updating":    updating,
		"error":       failure,
		"phase":       phase,
		"percent":     percent,
	}
	writeOK(out, result)
}

func decodeFilterInput(r *http.Request, value any) bool {
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	return d.Decode(value) == nil && errors.Is(d.Decode(new(any)), io.EOF)
}

func (w *WebServer) saveFilterList(out http.ResponseWriter, r *http.Request) {
	store := w.filterStore(out)
	if store == nil {
		return
	}
	var input filters.SourceInput
	if !decodeFilterInput(r, &input) {
		writeError(out, http.StatusBadRequest, "无效的过滤清单设置")
		return
	}
	id := chi.URLParam(r, "id")
	source, err := store.Save(id, input)
	if err != nil {
		filterListError(out, err)
		return
	}
	if source.Enabled {
		store.RefreshIfNeeded(source.ID)
	}
	writeOK(out, source)
}

func (w *WebServer) deleteFilterList(out http.ResponseWriter, r *http.Request) {
	store := w.filterStore(out)
	if store == nil {
		return
	}
	id := chi.URLParam(r, "id")
	var err error
	if id == legacyFilterID {
		err = w.api.cfg.Update(map[string]any{"geo": map[string]any{
			"ad_filter_url": "", "ad_filter_backup_url": []string{}, "ad_filter_enabled": false,
		}})
	} else {
		err = store.Delete(id)
	}
	if err != nil {
		filterListError(out, err)
		return
	}
	writeOK(out, nil)
}

func (w *WebServer) refreshFilterLists(out http.ResponseWriter, r *http.Request) {
	store := w.filterStore(out)
	if store == nil {
		return
	}
	var input struct {
		ID   string       `json:"id"`
		Kind filters.Kind `json:"kind"`
	}
	if !decodeFilterInput(r, &input) || (input.ID == "") == (input.Kind == "") {
		writeError(out, http.StatusBadRequest, "请选择要更新的过滤清单")
		return
	}
	var err error
	switch {
	case input.ID == legacyFilterID:
		cfg := w.api.cfg.Get()
		if cfg.Geo.AdFilterURL == "" && len(cfg.Geo.AdFilterBackupURL) == 0 {
			filterListError(out, filters.ErrNotFound)
			return
		}
		err = w.api.geoUpdater.StartUpdate("ad_filter")
	case input.Kind != "":
		err = w.api.geoUpdater.StartFilterUpdates(input.Kind)
	default:
		err = store.StartRefresh(input.ID, "")
	}
	if err != nil {
		filterListError(out, err)
		return
	}
	writeOK(out, nil)
}

func filterListError(out http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, filters.ErrInvalid):
		writeError(out, http.StatusBadRequest, "请输入有效名称和 HTTP 或 HTTPS 清单地址")
	case errors.Is(err, filters.ErrDuplicate):
		writeError(out, http.StatusConflict, "同一类清单中已经有这个地址")
	case errors.Is(err, filters.ErrLimit):
		writeError(out, http.StatusBadRequest, "最多可添加 24 条过滤清单来源")
	case errors.Is(err, filters.ErrNotFound):
		writeError(out, http.StatusNotFound, "过滤清单不存在")
	case errors.Is(err, filters.ErrBusy), errors.Is(err, updater.ErrUpdateInProgress):
		writeError(out, http.StatusConflict, "过滤清单正在更新")
	default:
		writeError(out, http.StatusInternalServerError, "无法保存过滤清单")
	}
}
