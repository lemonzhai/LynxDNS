package api

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/lynxdns/lynxdns-core/internal/config"
	xlog "github.com/lynxdns/lynxdns-core/internal/log"
)

// StartLuCIBridge serves the console on a socket accessible only to
// the local LuCI process. It never adds a network listener.
func (w *WebServer) StartLuCIBridge(path string, c config.WebConfig) error {
	if path == "" {
		return nil
	}
	w.lifecycle.Lock()
	defer w.lifecycle.Unlock()
	if w.bridge != nil {
		return errors.New("LuCI console bridge already listening")
	}
	dir := filepath.Dir(path)
	if err := os.Mkdir(dir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	if i, err := os.Lstat(dir); err != nil || !i.IsDir() || i.Mode().Perm() != 0700 {
		return fmt.Errorf("LuCI console socket directory must be private: %s", dir)
	}
	if old, err := os.Lstat(path); err == nil {
		if old.Mode()&os.ModeSocket == 0 {
			return errors.New("LuCI console socket path is occupied")
		}
		conn, err := net.DialTimeout("unix", path, time.Second)
		if err == nil {
			_ = conn.Close()
			return errors.New("LuCI console socket already in use")
		}
		if !errors.Is(err, syscall.ECONNREFUSED) {
			return err
		}
		if err := os.Remove(path); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	listener, err := net.Listen("unix", path)
	if err != nil {
		return err
	}
	if err := os.Chmod(path, 0600); err != nil {
		_ = listener.Close()
		return err
	}
	handler := w.handler(config.WebConfig{Addr: "127.0.0.1"}, true)
	if c.TLSCert != "" || c.ProxyHTTPS {
		inner := handler
		handler = http.HandlerFunc(func(out http.ResponseWriter, r *http.Request) {
			// Only LuCI can reach this socket; its CGI HTTPS state is forwarded
			// as a fixed internal header, never copied from a client header.
			if r.Header.Get("X-LynxDNS-LuCI-HTTPS") != "1" {
				out.Header().Set("Cache-Control", "no-store")
				writeError(out, 403, "请通过 HTTPS 打开 LuCI 控制台入口")
				return
			}
			inner.ServeHTTP(out, r)
		})
	}
	server := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 32 << 10}
	w.bridge = server
	w.bridgeRunning.Store(true)
	go func() {
		err := server.Serve(listener)
		if !errors.Is(err, http.ErrServerClosed) {
			w.bridgeRunning.Store(false)
			xlog.Error("LuCI console listener: %v", err)
		}
	}()
	return nil
}

func (w *WebServer) IsBridgeRunning() bool { return w.bridgeRunning.Load() }
