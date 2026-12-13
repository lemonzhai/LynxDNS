package api

import (
	"net/http"
	"strconv"
	"time"

	"github.com/lynxdns/lynxdns-core/internal/resolver"
)

func (s *Server) handleQuerySummary(w http.ResponseWriter, r *http.Request) {
	span := queryRange(r.URL.Query().Get("range"))
	if span == 0 {
		writeError(w, http.StatusBadRequest, "无效的时间范围")
		return
	}
	now := time.Now()
	writeOK(w, s.resolver.SummarizeQueries(now.Add(-time.Duration(span)*time.Second), now))
}

func (s *Server) handleQueryHistory(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var before uint64
	limit := 40
	if raw := q.Get("before"); raw != "" {
		parsed, err := strconv.ParseUint(raw, 10, 64)
		if err != nil || parsed == 0 {
			writeError(w, http.StatusBadRequest, "查询记录游标无效")
			return
		}
		before = parsed
	}
	if raw := q.Get("limit"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 || parsed > 100 {
			writeError(w, http.StatusBadRequest, "每批记录数必须在 1 至 100 之间")
			return
		}
		limit = parsed
	}
	page, err := s.resolver.ReadQueryHistory(r.Context(), before, limit, resolver.QueryHistoryFilter{
		Domain: q.Get("domain"), Client: q.Get("client"), Type: q.Get("type"),
		Action: q.Get("action"), Upstream: q.Get("upstream"),
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "无法读取本地查询记录")
		return
	}
	writeOK(w, page)
}

func (s *Server) clearQueryHistory(w http.ResponseWriter, _ *http.Request) {
	if err := s.resolver.ClearQueryHistory(); err != nil {
		writeError(w, http.StatusInternalServerError, "无法删除本地查询记录")
		return
	}
	writeOK(w, nil)
}

func (s *Server) handleQueryArchiveStatus(w http.ResponseWriter, _ *http.Request) {
	writeOK(w, s.resolver.QueryArchiveStatus())
}
