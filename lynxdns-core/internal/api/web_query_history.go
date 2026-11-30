package api

import (
	"net/http"
	"strconv"

	"github.com/lynxdns/lynxdns-core/internal/resolver"
)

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
	writeOK(w, s.resolver.GetQueryHistory(before, limit, resolver.QueryHistoryFilter{
		Domain: q.Get("domain"), Client: q.Get("client"), Type: q.Get("type"),
		Action: q.Get("action"), Upstream: q.Get("upstream"),
	}))
}
