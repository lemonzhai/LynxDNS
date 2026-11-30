package api

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"time"
)

const consoleSetupGrantTTL = 60 * time.Second

type consoleSetupGrant struct {
	digest  [32]byte
	expires time.Time
}

// Only the private LuCI socket exposes this route. LuCI checks its own
// administrator session and CSRF token before requesting a grant.
func (w *WebServer) issueSetupGrant(out http.ResponseWriter, _ *http.Request) {
	if ConsolePasswordState(w.stateDir) != "initial" {
		writeError(out, http.StatusConflict, "控制台密码已设置或凭据不可用，请刷新服务管理页")
		return
	}
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		writeError(out, http.StatusInternalServerError, "无法建立首次设置会话")
		return
	}
	w.mu.Lock()
	w.setupGrant = consoleSetupGrant{digest: sha256.Sum256(raw[:]), expires: time.Now().Add(consoleSetupGrantTTL)}
	w.mu.Unlock()
	writeOK(out, map[string]string{"ticket": hex.EncodeToString(raw[:])})
}

func (w *WebServer) redeemSetupGrant(secure bool) http.HandlerFunc {
	return func(out http.ResponseWriter, r *http.Request) {
		var in struct {
			Ticket string `json:"ticket"`
		}
		decoder := json.NewDecoder(http.MaxBytesReader(out, r.Body, 256))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&in); err != nil || len(in.Ticket) != 64 {
			writeError(out, http.StatusBadRequest, "无效的首次设置凭证")
			return
		}
		raw, err := hex.DecodeString(in.Ticket)
		if err != nil {
			writeError(out, http.StatusBadRequest, "无效的首次设置凭证")
			return
		}
		digest := sha256.Sum256(raw)
		w.mu.Lock()
		valid := time.Now().Before(w.setupGrant.expires) && subtle.ConstantTimeCompare(digest[:], w.setupGrant.digest[:]) == 1
		if valid {
			w.setupGrant = consoleSetupGrant{}
		}
		w.mu.Unlock()
		if !valid || ConsolePasswordState(w.stateDir) != "initial" {
			writeError(out, http.StatusForbidden, "首次设置凭证已失效，请从 iStoreOS 重新点击「初始化控制台」")
			return
		}
		w.writeLoginSession(out, r, secure, false, true, true)
	}
}
