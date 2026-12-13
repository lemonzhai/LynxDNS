package api

import (
	"context"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/lynxdns/lynxdns-core/internal/config"
	xlog "github.com/lynxdns/lynxdns-core/internal/log"
	"github.com/lynxdns/lynxdns-core/internal/programupdate"
	"github.com/lynxdns/lynxdns-core/internal/storage"
)

//go:embed webdist
var webFiles embed.FS

const (
	consoleCookieName = "lynxdns_console"
	// Browsers forbid HTTP from replacing an existing Secure cookie with the
	// same scope, even when it belongs to a previous HTTPS listener or port.
	consoleHTTPCookieName = "lynxdns_console_http"
)

type consoleCookieContextKey struct{}

func requestConsoleCookieName(r *http.Request) string {
	name, _ := r.Context().Value(consoleCookieContextKey{}).(string)
	return name
}

const sessionTTL = 12 * time.Hour
const reauthTTL = 5 * time.Minute
const initialConsolePassword = "admin"

type webCredential struct {
	Salt string `json:"salt"`
	Hash string `json:"hash"`
}
type webSession struct {
	cookieName string
	observer   bool
	initial    bool
	setup      bool
	expires    time.Time
	verified   time.Time
}
type WebServer struct {
	stateDir      string
	api           *Server
	metrics       *Metrics
	updates       programupdate.Service
	updateOffer   programupdate.Release
	updateOfferAt time.Time
	mu            sync.Mutex
	sessions      map[[32]byte]webSession
	failures      []time.Time
	setupGrant    consoleSetupGrant
	verifySlots   chan struct{}
	lifecycle     sync.Mutex
	listener      *http.Server
	listenIP      string
	managedCancel context.CancelFunc
	bridge        *http.Server
	running       atomic.Bool
	bridgeRunning atomic.Bool
}

func NewWebServer(api *Server, stateDir string, metrics *Metrics) *WebServer {
	return &WebServer{api: api, stateDir: stateDir, metrics: metrics, sessions: make(map[[32]byte]webSession), verifySlots: make(chan struct{}, 1)}
}

func SaveConsolePassword(stateDir, pass string) error {
	return SaveConsoleCredential(stateDir, pass, false)
}
func credentialName(observer bool) string {
	if observer {
		return "observer.json"
	}
	return "credential.json"
}
func SaveConsoleCredential(stateDir, pass string, observer bool) error {
	return saveConsoleCredential(stateDir, pass, observer, storage.WriteFile)
}

func validConsolePassword(pass string) bool {
	return len(pass) > 0 && len(pass) <= 128 && !strings.ContainsAny(pass, "\r\n\x00")
}

func saveConsoleCredential(stateDir, pass string, observer bool, publish func(string, []byte) error) error {
	if !validConsolePassword(pass) {
		return errors.New("password must not be empty or exceed 128 bytes and must not contain line breaks or NUL bytes")
	}
	if err := os.MkdirAll(stateDir, 0700); err != nil {
		return err
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return err
	}
	hash, err := pbkdf2.Key(sha256.New, pass, salt, 600000, 32)
	if err != nil {
		return err
	}
	data, err := json.Marshal(webCredential{hex.EncodeToString(salt), hex.EncodeToString(hash)})
	if err != nil {
		return err
	}
	return publish(filepath.Join(stateDir, credentialName(observer)), data)
}

// An unreadable or invalid credential must never enable the initial password.
func readConsoleCredential(stateDir string, observer bool) (salt, hash []byte, missing bool) {
	path := filepath.Join(stateDir, credentialName(observer))
	info, err := os.Lstat(path)
	if err != nil {
		return nil, nil, errors.Is(err, os.ErrNotExist)
	}
	if !info.Mode().IsRegular() || info.Size() > 4096 {
		return nil, nil, false
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, false
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 4097))
	var c webCredential
	if err != nil || len(data) > 4096 || json.Unmarshal(data, &c) != nil {
		return nil, nil, false
	}
	salt, e1 := hex.DecodeString(c.Salt)
	hash, e2 := hex.DecodeString(c.Hash)
	if e1 != nil || e2 != nil || len(salt) != 16 || len(hash) != 32 {
		return nil, nil, false
	}
	return salt, hash, false
}

// ConsolePasswordState reports only provisioning state for the local platform UI.
func ConsolePasswordState(stateDir string) string {
	_, hash, missing := readConsoleCredential(stateDir, false)
	if missing {
		return "initial"
	}
	if hash == nil {
		return "unavailable"
	}
	return "configured"
}

func (w *WebServer) authenticate(username, password string, allowInitial bool) (observer, initial bool, status int) {
	now := time.Now()
	w.mu.Lock()
	available := w.failures[:0]
	for _, f := range w.failures {
		if now.Sub(f) < time.Minute {
			available = append(available, f)
		}
	}
	w.failures = available
	locked := len(available) >= 8
	w.mu.Unlock()
	if locked || len(password) > 128 {
		return false, false, http.StatusTooManyRequests
	}
	select {
	case w.verifySlots <- struct{}{}:
		defer func() { <-w.verifySlots }()
	default:
		return false, false, http.StatusTooManyRequests
	}
	switch username {
	case "root":
	case "observer":
		observer = true
	default:
		return false, false, w.rejectPassword()
	}
	// Password length is enforced when setting a credential. Here, verify any
	// nonempty password against the stored hash.
	if password == "" {
		return false, false, w.rejectPassword()
	}
	salt, hash, missing := readConsoleCredential(w.stateDir, observer)
	if hash == nil {
		if observer {
			return false, false, w.rejectPassword()
		}
		if missing && allowInitial {
			if subtle.ConstantTimeCompare([]byte(password), []byte(initialConsolePassword)) == 1 {
				return false, true, 0
			}
			return false, false, w.rejectPassword()
		}
		if missing {
			return false, false, http.StatusPreconditionRequired
		}
		return false, false, http.StatusServiceUnavailable
	}
	key, err := pbkdf2.Key(sha256.New, password, salt, 600000, 32)
	if err == nil && subtle.ConstantTimeCompare(hash, key) == 1 {
		return observer, false, 0
	}
	return false, false, w.rejectPassword()
}

func (w *WebServer) rejectPassword() int {
	w.mu.Lock()
	w.failures = append(w.failures, time.Now())
	w.mu.Unlock()
	return http.StatusUnauthorized
}

func (w *WebServer) session(r *http.Request) ([32]byte, webSession, bool) {
	name := requestConsoleCookieName(r)
	c, err := r.Cookie(name)
	if err != nil || len(c.Value) != 64 {
		return [32]byte{}, webSession{}, false
	}
	key := sha256.Sum256([]byte(c.Value))
	w.mu.Lock()
	defer w.mu.Unlock()
	s, ok := w.sessions[key]
	if ok && time.Now().Before(s.expires) {
		if s.cookieName == name {
			return key, s, true
		}
		return [32]byte{}, webSession{}, false
	}
	delete(w.sessions, key)
	return key, webSession{}, false
}

func (w *WebServer) login(secure bool, allowInitial func(*http.Request) bool) http.HandlerFunc {
	return func(out http.ResponseWriter, r *http.Request) {
		var in struct {
			Username string `json:"username"`
			Password string `json:"password"`
		}
		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()
		if decoder.Decode(&in) != nil {
			writeError(out, 400, "无效的登录请求")
			return
		}
		observer, initial, code := w.authenticate(in.Username, in.Password, allowInitial(r))
		if code != 0 {
			msg := "账号或密码错误"
			if code == 429 {
				msg = "请求过于频繁，请稍后重试"
			}
			if code == http.StatusPreconditionRequired {
				msg = "请从 iStoreOS 服务管理点击「初始化控制台」，或在本机设置密码"
			}
			if code == http.StatusServiceUnavailable {
				msg = "控制台凭据无法读取，请在 iStoreOS 服务管理或本机重设密码"
			}
			writeError(out, code, msg)
			return
		}
		w.writeLoginSession(out, r, secure, observer, initial, false)
	}
}

func (w *WebServer) writeLoginSession(out http.ResponseWriter, r *http.Request, secure, observer, initial, setup bool) {
	token := make([]byte, 32)
	if _, err := rand.Read(token); err != nil {
		writeError(out, 500, "无法建立会话")
		return
	}
	value := hex.EncodeToString(token)
	now := time.Now()
	key, _, _ := w.session(r)
	w.mu.Lock()
	delete(w.sessions, key)
	for k, s := range w.sessions {
		if !s.expires.After(now) {
			delete(w.sessions, k)
		}
	}
	if len(w.sessions) >= 64 {
		w.mu.Unlock()
		writeError(out, 429, "会话数已达上限")
		return
	}
	ttl := sessionTTL
	if initial {
		ttl = reauthTTL
	}
	name := requestConsoleCookieName(r)
	w.sessions[sha256.Sum256([]byte(value))] = webSession{cookieName: name, expires: now.Add(ttl), verified: now, observer: observer, initial: initial, setup: setup}
	w.mu.Unlock()
	http.SetCookie(out, &http.Cookie{Name: name, Value: value, Path: "/", HttpOnly: true, Secure: secure, SameSite: http.SameSiteStrictMode, Expires: now.Add(ttl)})
	writeOK(out, map[string]bool{"authenticated": true})
}

func (w *WebServer) protected(next http.Handler) http.Handler {
	return http.HandlerFunc(func(out http.ResponseWriter, r *http.Request) {
		if _, s, ok := w.session(r); !ok {
			writeError(out, 401, "请登录")
			return
		} else if s.initial && ConsolePasswordState(w.stateDir) != "initial" {
			writeError(out, 401, "初始会话已失效，请重新登录")
			return
		} else if s.initial && r.URL.Path != "/web/api/v1/session" && r.URL.Path != "/web/api/v1/initial-password" && r.URL.Path != "/web/api/v1/logout" {
			writeError(out, 403, "请先设置新密码")
			return
		} else if r.Method != http.MethodGet && w.updates.Active() && !strings.HasPrefix(r.URL.Path, "/web/api/v1/updates/") && r.URL.Path != "/web/api/v1/logout" && r.URL.Path != "/web/api/v1/reauth" {
			writeError(out, 409, "内核正在更新，请等任务完成后再修改设置")
			return
		} else if s.observer && r.Method != http.MethodGet && r.URL.Path != "/web/api/v1/logout" {
			writeError(out, 403, "观察员没有写入权限")
			return
		}
		next.ServeHTTP(out, r)
	})
}

func (w *WebServer) reauth(out http.ResponseWriter, r *http.Request) {
	var in struct {
		Password string `json:"password"`
	}
	if json.NewDecoder(r.Body).Decode(&in) != nil {
		writeError(out, 401, "无法验证密码")
		return
	}
	if _, _, code := w.authenticate("root", in.Password, false); code != 0 {
		writeError(out, 401, "无法验证密码")
		return
	}
	key, _, ok := w.session(r)
	if !ok {
		writeError(out, 401, "请登录")
		return
	}
	w.mu.Lock()
	if s, exists := w.sessions[key]; exists {
		s.verified = time.Now()
		w.sessions[key] = s
	}
	w.mu.Unlock()
	writeOK(out, map[string]bool{"verified": true})
}

func (w *WebServer) setInitialPassword(secure bool, allowInitial func(*http.Request) bool) http.HandlerFunc {
	return func(out http.ResponseWriter, r *http.Request) {
		if _, session, ok := w.session(r); !ok || !session.initial || (!session.setup && !allowInitial(r)) {
			writeError(out, 403, "仅可在首次登录时设置密码")
			return
		}
		var in struct {
			Password string `json:"password"`
		}
		dec := json.NewDecoder(r.Body)
		dec.DisallowUnknownFields()
		if dec.Decode(&in) != nil || !validConsolePassword(in.Password) {
			writeError(out, 400, "密码不能为空，最多 128 字节，且不能含换行或 NUL 字符")
			return
		}
		// A password set concurrently in LuCI or on the CLI takes precedence.
		if err := saveConsoleCredential(w.stateDir, in.Password, false, storage.CreateFile); err != nil {
			if errors.Is(err, os.ErrExist) {
				writeError(out, 401, "密码已设置，请重新登录")
			} else {
				writeError(out, 500, "无法保存控制台密码，请在 iStoreOS 服务管理或本机设置")
			}
			return
		}
		w.mu.Lock()
		for k, s := range w.sessions {
			if s.initial {
				delete(w.sessions, k)
			}
		}
		w.mu.Unlock()
		clearConsoleCookie(out, r, secure)
		writeOK(out, nil)
	}
}

func clearConsoleCookie(out http.ResponseWriter, r *http.Request, secure bool) {
	http.SetCookie(out, &http.Cookie{Name: requestConsoleCookieName(r), Path: "/", MaxAge: -1, HttpOnly: true, Secure: secure, SameSite: http.SameSiteStrictMode})
}

func validWebRequest(r *http.Request, c config.WebConfig) bool {
	u, err := url.Parse("http://" + r.Host)
	if err != nil || u.Hostname() == "" || u.Path != "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	ip := net.ParseIP(c.Addr)
	if !c.ProxyHTTPS && ip != nil {
		hostIP := net.ParseIP(u.Hostname())
		if ip.IsLoopback() {
			if !strings.EqualFold(u.Hostname(), "localhost") && (hostIP == nil || !hostIP.IsLoopback()) {
				return false
			}
		} else if c.TLSCert == "" && !ip.Equal(hostIP) {
			// Plain HTTP on the management network only accepts the configured IP as Host.
			return false
		}
	}
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		return true
	}
	proto := "http"
	if c.TLSCert != "" || c.ProxyHTTPS {
		proto = "https"
	}
	return r.Header.Get("X-LynxDNS-Request") == "1" && strings.EqualFold(r.Header.Get("Origin"), proto+"://"+r.Host)
}

func (w *WebServer) Handler(c config.WebConfig) http.Handler {
	return w.handler(c, false)
}

func (w *WebServer) handler(c config.WebConfig, luciBridge bool) http.Handler {
	allowInitial := func(r *http.Request) bool {
		if luciBridge {
			return true
		}
		if c.ProxyHTTPS || !net.ParseIP(c.Addr).IsLoopback() {
			return false
		}
		peer, _, err := net.SplitHostPort(r.RemoteAddr)
		return err == nil && net.ParseIP(peer).IsLoopback()
	}
	p := w.api
	r := chi.NewRouter()
	r.Use(middleware.Recoverer)
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(out http.ResponseWriter, r *http.Request) {
			out.Header().Set("X-Content-Type-Options", "nosniff")
			out.Header().Set("X-Frame-Options", "DENY")
			out.Header().Set("Referrer-Policy", "no-referrer")
			out.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; object-src 'none'; frame-ancestors 'none'; base-uri 'self'")
			if !validWebRequest(r, c) {
				writeError(out, 403, "请求来源不受信任")
				return
			}
			bodyLimit := int64(1 << 20)
			if r.Method == http.MethodPost && r.URL.Path == "/web/api/v1/migration/adguard/preview" {
				bodyLimit = maxAdGuardPreviewJSONBytes
			}
			r.Body = http.MaxBytesReader(out, r.Body, bodyLimit)
			next.ServeHTTP(out, r)
		})
	})
	secure := c.TLSCert != "" || c.ProxyHTTPS
	name := consoleHTTPCookieName
	if secure || luciBridge {
		// LuCI's private socket uses the existing cookie name for the proxy.
		name = consoleCookieName
	}
	r.Route("/web/api/v1", func(r chi.Router) {
		r.Use(func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(out http.ResponseWriter, r *http.Request) {
				out.Header().Set("Cache-Control", "no-store")
				next.ServeHTTP(out, r.WithContext(context.WithValue(r.Context(), consoleCookieContextKey{}, name)))
			})
		})
		r.Post("/login", w.login(secure, allowInitial))
		if luciBridge {
			r.Post("/setup-grant", w.issueSetupGrant)
		} else {
			r.Post("/setup", w.redeemSetupGrant(secure))
		}
		r.Group(func(r chi.Router) {
			r.Use(w.protected)
			r.Get("/session", func(out http.ResponseWriter, r *http.Request) {
				_, s, _ := w.session(r)
				writeOK(out, map[string]bool{"authenticated": true, "recently_verified": !s.observer && !s.initial && time.Since(s.verified) < reauthTTL, "observer": s.observer, "password_change_required": s.initial})
			})
			r.Post("/reauth", w.reauth)
			r.Post("/initial-password", w.setInitialPassword(secure, allowInitial))
			r.Post("/logout", func(out http.ResponseWriter, r *http.Request) {
				key, _, _ := w.session(r)
				w.mu.Lock()
				delete(w.sessions, key)
				w.mu.Unlock()
				clearConsoleCookie(out, r, secure)
				writeOK(out, nil)
			})
			r.Get("/version", p.handleVersion)
			r.Get("/status", p.handleStatus)
			r.Get("/dns/stats", p.handleDNSStats)
			r.Delete("/dns/cache", p.handleClearCache)
			r.Get("/metrics", w.getMetrics)
			r.Get("/overview", w.getOverview)
			r.Patch("/overview/retention", w.setOverviewRetention)
			r.Delete("/overview/statistics", w.clearOverviewStatistics)
			r.Get("/config", func(out http.ResponseWriter, r *http.Request) {
				c := p.cfg.Get()
				activeDataDir := c.Geo.DataDir
				if p.geoMgr != nil {
					activeDataDir = p.geoMgr.DataDir()
				}
				geo := struct {
					config.GeoConfig
					ActiveDataDir string `json:"active_data_dir"`
					StorageRoot   string `json:"storage_root"`
				}{c.Geo, activeDataDir, p.cfg.StateDir()}
				encrypted := c.Server.Encrypted
				writeOK(out, map[string]any{"dns": c.DNS, "advanced": c.Advanced, "geo": geo, "routing": c.Routing, "log": c.Log,
					"encrypted_dns": map[string]string{"dot": encrypted.DoT, "doh": encrypted.DoH, "doq": encrypted.DoQ, "doh3": encrypted.DoH3, "client_id_host": encrypted.ClientIDHost}})
			})
			r.Patch("/config", w.patchConfig)
			r.Get("/protection/services", func(out http.ResponseWriter, _ *http.Request) { writeOK(out, p.resolver.Services()) })
			r.Post("/protection/services/sync", w.syncServices)
			r.Get("/protection/status", w.protectionStatus)
			r.Post("/protection/apple-profile", w.appleProfile)
			r.Post("/migration/adguard/preview", w.previewAdGuard)
			r.Get("/routing/options", w.routingOptions)
			r.Post("/dns/lookup", p.handleLookup)
			r.Post("/dns/test-upstream", testUpstream)
			r.Get("/rules", p.handleGetRules)
			r.Post("/rules", p.handleAddRule)
			r.Get("/rules/export", p.handleExportRules)
			r.Post("/rules/import", p.handleImportRules)
			r.Put("/rules/{id}", p.handleUpdateRule)
			r.Delete("/rules/{id}", p.handleDeleteRule)
			r.Post("/rules/order", p.handleReorderRules)
			r.Get("/geo/status", p.handleGeoStatus)
			r.Post("/geo/update", p.handleGeoUpdate)
			r.Get("/geo/sources", p.handleGeoSources)
			w.routesFilterLists(r)
			r.Get("/geo/filter-rules", w.getCustomFilterRules)
			r.Put("/geo/filter-rules", w.saveCustomFilterRules)
			r.Get("/geo/filter-rules/test", w.testCustomFilterRules)
			r.Post("/geo/filter-rules/test", w.testCustomFilterRules)
			r.Get("/geo/progress", p.handleGeoProgress)
			r.Get("/geo/history", p.handleGeoHistory)
			r.Get("/queries/recent", p.handleRecentQueries)
			r.Get("/queries/history", p.handleQueryHistory)
			r.Get("/queries/history/status", p.handleQueryArchiveStatus)
			r.Delete("/queries/history", p.clearQueryHistory)
			r.Get("/queries/summary", p.handleQuerySummary)
			r.Get("/logs", w.getLogs)
			r.Delete("/logs", w.clearLogs)
			w.updateRoutes(r)
		})
		r.NotFound(func(out http.ResponseWriter, r *http.Request) { writeError(out, 404, "接口不存在") })
	})
	r.Get("/*", serveConsole)
	return r
}

func acceptsGzip(header string) bool {
	for _, part := range strings.Split(header, ",") {
		kind, param, _ := strings.Cut(strings.TrimSpace(part), ";")
		if !strings.EqualFold(strings.TrimSpace(kind), "gzip") {
			continue
		}
		if param == "" {
			return true
		}
		param = strings.TrimSpace(param)
		if strings.HasPrefix(param, "q=") {
			weight, err := strconv.ParseFloat(param[2:], 64)
			return err == nil && weight > 0 && weight <= 1
		}
	}
	return false
}

func serveConsole(out http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/")
	if strings.HasPrefix(name, "assets/") && !strings.HasSuffix(name, ".gz") {
		if !fs.ValidPath(name) {
			http.NotFound(out, r)
			return
		}
		b, err := webFiles.ReadFile("webdist/" + name)
		if err != nil {
			http.NotFound(out, r)
			return
		}
		if x := mime.TypeByExtension(filepath.Ext(name)); x != "" {
			out.Header().Set("Content-Type", x)
		}
		out.Header().Set("Vary", "Accept-Encoding")
		if acceptsGzip(r.Header.Get("Accept-Encoding")) {
			if gz, err := webFiles.ReadFile("webdist/" + name + ".gz"); err == nil {
				b = gz
				out.Header().Set("Content-Encoding", "gzip")
			}
		}
		out.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		_, _ = out.Write(b)
		return
	}
	if strings.Contains(name, ".") {
		http.NotFound(out, r)
		return
	}
	b, err := webFiles.ReadFile("webdist/index.html")
	if err != nil {
		http.Error(out, "Console assets not built", 503)
		return
	}
	out.Header().Set("Content-Type", "text/html; charset=utf-8")
	out.Header().Set("Cache-Control", "no-store")
	_, _ = out.Write(b)
}

func (w *WebServer) Start(c config.WebConfig) error {
	w.lifecycle.Lock()
	defer w.lifecycle.Unlock()
	if w.managedCancel != nil {
		return errors.New("managed console already listening")
	}
	return w.startLocked(c)
}

func (w *WebServer) startLocked(c config.WebConfig) error {
	if w.listener != nil {
		return errors.New("console already listening")
	}
	if _, err := webFiles.ReadFile("webdist/index.html"); err != nil {
		return errors.New("console assets not built")
	}
	var tlsConfig *tls.Config
	if c.TLSCert != "" {
		cert, err := tls.LoadX509KeyPair(c.TLSCert, c.TLSKey)
		if err != nil {
			return err
		}
		tlsConfig = &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{cert}}
	}
	bind := net.JoinHostPort(c.Addr, strconv.Itoa(c.Port))
	l, err := net.Listen("tcp", bind)
	if err != nil {
		return err
	}
	srv := &http.Server{Addr: bind, Handler: w.Handler(c), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 32 << 10, TLSConfig: tlsConfig}
	w.listener = srv
	w.listenIP = c.Addr
	w.running.Store(true)
	go func() {
		var err error
		if tlsConfig != nil {
			err = srv.ServeTLS(l, "", "")
		} else {
			err = srv.Serve(l)
		}
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			w.lifecycle.Lock()
			if w.listener == srv {
				w.listener = nil
				w.listenIP = ""
				w.running.Store(false)
			}
			w.lifecycle.Unlock()
			xlog.Error("console listener: %v", err)
		}
	}()
	return nil
}

func (w *WebServer) Stop(ctx context.Context) {
	w.lifecycle.Lock()
	defer w.lifecycle.Unlock()
	if w.managedCancel != nil {
		w.managedCancel()
		w.managedCancel = nil
	}
	if w.bridge != nil {
		w.bridgeRunning.Store(false)
		if w.bridge.Shutdown(ctx) != nil {
			_ = w.bridge.Close()
		}
		w.bridge = nil
	}
	if w.listener != nil {
		w.running.Store(false)
		if w.listener.Shutdown(ctx) != nil {
			_ = w.listener.Close()
		}
		w.listener = nil
		w.listenIP = ""
	}
}

func (w *WebServer) routingOptions(out http.ResponseWriter, _ *http.Request) {
	cfg := w.api.cfg.Get()
	loaded, categories := w.api.geoMgr.GeositeCategories()
	mode := "loose"
	if cfg.Advanced.LeakProtection.Enabled {
		mode = cfg.Advanced.LeakProtection.Mode
	}
	writeOK(out, map[string]any{
		"geosite_loaded":  loaded,
		"categories":      categories,
		"defaults":        config.DefaultConfig().Routing.Geosite,
		"protection_mode": mode,
	})
}

func (w *WebServer) patchConfig(out http.ResponseWriter, r *http.Request) {
	var patch map[string]any
	if json.NewDecoder(r.Body).Decode(&patch) != nil || len(patch) == 0 {
		writeError(out, 400, "无效的配置")
		return
	}
	for key, value := range patch {
		switch key {
		case "dns", "advanced", "routing", "geo", "log":
		default:
			writeError(out, 400, "此字段需由本机管理")
			return
		}
		fields, ok := value.(map[string]any)
		if !ok {
			writeError(out, 400, "无效的配置段")
			return
		}
		if _, changesLogPath := fields["file"]; key == "log" && changesLogPath {
			writeError(out, 400, "路径需由本机管理")
			return
		}
		if value, changed := fields["data_dir"]; key == "geo" && changed {
			dir, ok := value.(string)
			dir = strings.TrimSpace(dir)
			current := w.api.cfg.Get().Geo.DataDir
			if dir != current {
				dir = filepath.Clean(dir)
			}
			if !ok || dir == "" || (dir != current && w.api.cfg.CheckWebGeoDir(dir) != nil) {
				writeError(out, http.StatusBadRequest, "请输入应用目录内有效的 Geo 数据子目录")
				return
			}
			fields["data_dir"] = dir
		}
	}
	if err := w.api.cfg.Update(patch); err != nil {
		writeError(out, 400, err.Error())
		return
	}
	writeOK(out, nil)
}

func (w *WebServer) IsRunning() bool { return w.running.Load() }

func (w *WebServer) ListenIP() string {
	w.lifecycle.Lock()
	defer w.lifecycle.Unlock()
	return w.listenIP
}
