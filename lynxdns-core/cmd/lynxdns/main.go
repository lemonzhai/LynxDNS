package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/lynxdns/lynxdns-core/internal/api"
	xcache "github.com/lynxdns/lynxdns-core/internal/cache"
	xclient "github.com/lynxdns/lynxdns-core/internal/client"
	"github.com/lynxdns/lynxdns-core/internal/config"
	"github.com/lynxdns/lynxdns-core/internal/filters"
	"github.com/lynxdns/lynxdns-core/internal/geodata"
	xlog "github.com/lynxdns/lynxdns-core/internal/log"
	"github.com/lynxdns/lynxdns-core/internal/programupdate"
	"github.com/lynxdns/lynxdns-core/internal/resolver"
	"github.com/lynxdns/lynxdns-core/internal/rules"
	xserver "github.com/lynxdns/lynxdns-core/internal/server"
	"github.com/lynxdns/lynxdns-core/internal/updater"
	"github.com/miekg/dns"
)

var (
	version     = "1.0.45"
	buildTime   = ""
	goVersion   = ""
	buildOS     = ""
	buildArch   = ""
	configPath  = flag.String("config", "/etc/lynxdns/config.yaml", "path to config file")
	showVersion = flag.Bool("version", false, "show version")
)

func init() {
	// On OpenWrt, Go's time.Local defaults to UTC because there's no /etc/localtime or zoneinfo.
	// Read /etc/TZ (OpenWrt's timezone file, e.g. "CST-8" meaning UTC+8) and override time.Local.
	// NOTE: We cannot use time.LoadLocation("Local") because Go caches the local timezone
	// in sync.Once — it won't re-read after we change the TZ env var.
	if tzData, err := os.ReadFile("/etc/TZ"); err == nil {
		tzStr := strings.TrimSpace(string(tzData))
		if tzStr != "" {
			if offset := parseTZOffset(tzStr); offset != nil {
				time.Local = time.FixedZone("Local", *offset)
			}
		}
	}
}

// parseTZOffset parses OpenWrt /etc/TZ format like "CST-8" (UTC+8) or "GMT+5" (UTC-5)
func parseTZOffset(tz string) *int {
	// OpenWrt /etc/TZ format: "NAME[+|-]HOURS[:MINUTES]"
	// Note: POSIX convention is inverted: "CST-8" means 8 hours EAST of UTC (UTC+8)
	for i := len(tz) - 1; i >= 0; i-- {
		if tz[i] == '+' || tz[i] == '-' {
			sign := tz[i]
			offsetStr := tz[i+1:]
			var hours, minutes int
			parts := strings.SplitN(offsetStr, ":", 2)
			hours, _ = strconv.Atoi(parts[0])
			if len(parts) > 1 {
				minutes, _ = strconv.Atoi(parts[1])
			}
			totalSeconds := hours*3600 + minutes*60
			// POSIX convention: CST-8 means UTC+8 (sign is inverted)
			if sign == '-' {
				seconds := totalSeconds
				return &seconds
			}
			negSeconds := -totalSeconds
			return &negSeconds
		}
	}
	return nil
}

func main() {
	setPassword := flag.Bool("console-set-password", false, "set the Web administrator password using one line on stdin; restart to revoke sessions")
	observerPassword := flag.Bool("console-set-observer-password", false, "set the optional read-only console password using stdin")
	checkHealth := flag.Bool("check-health", false, "verify the running build, console and DNS listeners")
	checkConfig := flag.Bool("check-config", false, "validate configuration without writing")
	adguardImport := flag.String("import-adguard", "", "preview migration from an AdGuardHome.yaml file")
	adguardDestination := flag.String("adguard-import-to", "", "write an imported profile in a new directory")
	adguardListeners := flag.Bool("adguard-import-listeners", false, "restore compatible source DNS listeners and TLS settings in the imported profile")
	platformSettings := flag.String("platform-settings", "", "read or edit offline platform settings (get/set/fill-dns/dnsmasq-target)")
	updateRun := flag.String("update-run", "", "internal platform update worker")
	updateRecover := flag.Bool("update-recover", false, "recover interrupted upgrade before starting the service")
	updateRollback := flag.Bool("update-rollback", false, "schedule a local rollback")
	updateStatus := flag.Bool("update-status", false, "show last platform update job")
	flag.Parse()
	if *adguardImport != "" || *adguardDestination != "" || *adguardListeners {
		if err := importAdGuardProfile(*adguardImport, *adguardDestination, *adguardListeners); err != nil {
			cliFail(err)
		}
		return
	}
	executable, _ := os.Executable()
	updates := programupdate.Service{Dir: filepath.Join(filepath.Dir(*configPath), "updates"), Config: *configPath, Executable: executable, Current: version}
	if *updateRun != "" {
		if err := updates.Run(*updateRun); err != nil {
			cliFail(err)
		}
		return
	}
	if *updateRecover {
		if filepath.Clean(executable) == "/etc/lynxdns/updates/restore" && filepath.Clean(*configPath) == "/etc/lynxdns/config.yaml" {
			updates.Executable = "/etc/lynxdns/lynxdns"
		}
		if err := updates.Recover(); err != nil {
			cliFail(err)
		}
		return
	}
	if *updateRollback {
		id := make([]byte, 16)
		if _, err := rand.Read(id); err != nil {
			cliFail(err)
		}
		if _, err := updates.Start(hex.EncodeToString(id), "rollback", "", ""); err != nil {
			cliFail(err)
		}
		return
	}
	if *updateStatus {
		j, err := updates.Latest()
		if err != nil {
			cliFail(err)
		}
		_ = json.NewEncoder(os.Stdout).Encode(j)
		return
	}
	if *setPassword || *observerPassword {
		sc := bufio.NewScanner(io.LimitReader(os.Stdin, 1024))
		if !sc.Scan() {
			cliFail(fmt.Errorf("enter a password on stdin"))
		}
		if err := api.SaveConsoleCredential(filepath.Join(filepath.Dir(*configPath), "console"), sc.Text(), *observerPassword); err != nil {
			cliFail(err)
		}
		return
	}
	if *checkHealth {
		if !programupdate.CheckHealth(*configPath, version, buildTime) {
			cliFail(fmt.Errorf("LynxDNS API, console or DNS is not ready"))
		}
		return
	}
	if *checkConfig {
		if _, err := os.Stat(*configPath); err != nil {
			cliFail(err)
		}
		if _, err := config.ReadValidated(*configPath); err != nil {
			cliFail(err)
		}
		return
	}
	if *platformSettings != "" {
		if err := offlineSettings(*platformSettings, *configPath, os.Stdin); err != nil {
			cliFail(err)
		}
		return
	}

	if *showVersion {
		fmt.Printf("LynxDNS v%s\n", version)
		os.Exit(0)
	}

	xlog.Info("LynxDNS v%s starting...", version)
	xlog.Info("timezone: %s (now: %s)", time.Local.String(), time.Now().Format("2006-01-02 15:04:05 MST"))

	cfgMgr := config.NewManager(*configPath)
	if err := cfgMgr.Load(); err != nil {
		xlog.Error("failed to load config file: %v", err)
		os.Exit(1)
	}

	cfg := cfgMgr.Get()

	xlog.SetLevel(xlog.ParseLevel(cfg.Log.Level))

	if cfg.Log.File != "" {
		maxSizeMB := cfg.Log.MaxSize
		if maxSizeMB <= 0 {
			maxSizeMB = 10
		}
		rfw, err := xlog.NewRotatingWriter(cfg.Log.File, maxSizeMB)
		if err == nil {
			xlog.AddOutput(rfw)
			xlog.Info("log file opened: %s (max_size: %dMB)", cfg.Log.File, maxSizeMB)
		} else {
			xlog.Warn("failed to open log file %s: %v", cfg.Log.File, err)
		}
	}

	dnsClient := xclient.New(time.Duration(cfg.Advanced.IdleTimeout) * time.Second)
	defer dnsClient.Close()

	dnsCache := xcache.New(cfg.Advanced.Cache.Size, cfg.Advanced.Cache.Lazy)

	ruleEngine := rules.NewEngine()
	if err := ruleEngine.OpenStore(filepath.Join(filepath.Dir(*configPath), "rules.json")); err != nil {
		xlog.Error("failed to load rules: %v", err)
		os.Exit(1)
	}

	geoMgr := geodata.NewManager(cfg.Geo.DataDir)
	listOptions := filters.StoreOptions{MaxActiveRules: cfg.Geo.FilterRuleLimit, LegacyIndex: cfg.Geo.FilterLegacyIndex}
	if lists, err := filters.OpenWithOptions(filepath.Join(filepath.Dir(*configPath), "filter-lists"), listOptions); err == nil {
		geoMgr.SetFilterLists(lists)
	} else {
		xlog.Warn("could not open DNS filter lists: %v", err)
	}
	if err := geoMgr.LoadAll(); err != nil {
		xlog.Warn("failed to load geo data: %v", err)
	}

	geoUpdater := updater.New(
		geoMgr,
		cfg.Geo.AutoUpdate,
		cfg.Geo.UpdateCron,
		cfg.Geo.GeositeURL,
		cfg.Geo.GeositeBackupURL,
		cfg.Geo.GeoipURL,
		cfg.Geo.GeoipBackupURL,
		cfg.Geo.AdFilterURL,
		cfg.Geo.AdFilterBackupURL,
	)
	geoUpdater.ConfigureFilters(cfg.Geo.FilterUpdateHours(), cfg.BuiltinAdFilterEnabled())

	res := resolver.New(cfg, dnsClient, dnsCache, ruleEngine, geoMgr)
	if err := res.LoadRegistry(cfgMgr.StateDir()); err != nil {
		xlog.Warn("using offline services: %v", err)
	}
	hostsCtx, stopHosts := context.WithCancel(context.Background())
	defer stopHosts()
	go res.WatchHosts(hostsCtx)
	stopHistory := res.StartQueryHistory(filepath.Join(filepath.Dir(*configPath), "query-history.json"))
	defer stopHistory()

	cfgMgr.OnChange(func(newCfg *config.FullConfig) {
		xlog.SetLevel(xlog.ParseLevel(newCfg.Log.Level))
		xlog.Info("config changed, updating resolver")
		res.UpdateConfig(newCfg)
		geoUpdater.Reconfigure(
			newCfg.Geo.AutoUpdate,
			newCfg.Geo.UpdateCron,
			newCfg.Geo.GeositeURL,
			newCfg.Geo.GeositeBackupURL,
			newCfg.Geo.GeoipURL,
			newCfg.Geo.GeoipBackupURL,
			newCfg.Geo.AdFilterURL,
			newCfg.Geo.AdFilterBackupURL,
		)
		geoUpdater.ConfigureFilters(newCfg.Geo.FilterUpdateHours(), newCfg.BuiltinAdFilterEnabled())
	})

	metrics := api.NewMetrics()
	closeOverview, err := metrics.StartOverview(filepath.Join(filepath.Dir(*configPath), "statistics"), func(err error) {
		xlog.Warn("could not save overview statistics: %v", err)
	})
	if err != nil {
		xlog.Warn("could not open overview statistics: %v", err)
	}
	defer closeOverview()
	dnsSrv := xserver.NewContext(cfg.Server.ListenAddr, cfg.Server.ListenPort, func(ctx context.Context, msg *dns.Msg, proto string, clientAddr net.Addr) *dns.Msg {
		var sample resolver.ResolutionSample
		peer := clientAddr.String()
		result := res.ResolveMeasuredContext(ctx, msg, peer, &sample)
		if sample.Recorded {
			domain, peer := res.QueryObservationIdentity(msg.Question[0].Name, peer)
			metrics.RecordQuery(time.Now(), sample, result != nil && (result.Rcode == dns.RcodeSuccess || result.Rcode == dns.RcodeNameError), domain, peer)
		}
		return result
	})
	dnsSrv.ConfigureEncrypted(cfg.Server.Encrypted)

	if cfg.Server.Enabled {
		if err := dnsSrv.Start(); err != nil {
			xlog.Error("failed to start DNS server: %v", err)
			os.Exit(1)
		}
	}

	geoUpdater.Start()

	bt := buildTime
	gv := goVersion
	bos := buildOS
	barch := buildArch
	if bt == "" {
		bt = time.Now().UTC().Format("2006-01-02T15:04:05Z")
	}
	if gv == "" {
		gv = runtime.Version()
	}
	if bos == "" {
		bos = runtime.GOOS
	}
	if barch == "" {
		barch = runtime.GOARCH
	}

	var apiSrv *api.Server
	apiSrv = api.NewServer(cfgMgr, res, ruleEngine, geoMgr, dnsCache, dnsClient, geoUpdater, version, nil)

	apiSrv.SetBuildInfo(bt, gv, bos, barch)
	webSrv := api.NewWebServer(apiSrv, filepath.Join(filepath.Dir(*configPath), "console"), metrics)
	webSrv.SetUpdates(updates)
	apiSrv.SetUpdateGuard(updates.Active)
	apiSrv.SetDNSRunning(dnsSrv.IsRunning)
	apiSrv.SetWebRunning(webSrv.IsRunning)
	apiSrv.SetWebBridgeRunning(webSrv.IsBridgeRunning)
	apiSrv.SetWebListenIP(webSrv.ListenIP)
	launchWeb := func(c config.WebConfig) {
		var err error
		if c.Interface == "" {
			err = webSrv.Start(c)
		} else {
			err = webSrv.StartManaged(c)
		}
		if err != nil {
			xlog.Warn("console unavailable: %v", err)
		}
		if err := webSrv.StartLuCIBridge(os.Getenv("LYNXDNS_LUCI_BRIDGE_SOCKET"), c); err != nil {
			xlog.Warn("LuCI console entry unavailable: %v", err)
		}
	}
	apiSrv.SetRestartFunc(func() {
		xlog.Info("performing graceful restart via API request")
		geoUpdater.Stop()
		dnsSrv.Stop()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		webSrv.Stop(ctx)
		apiSrv.Stop(ctx)
		cancel()

		if err := cfgMgr.Load(); err != nil {
			xlog.Error("restart config load failed: %v", err)
			return
		}
		cfg := cfgMgr.Get()
		xlog.SetLevel(xlog.ParseLevel(cfg.Log.Level))

		outputs := []io.Writer{os.Stdout}
		if cfg.Log.File != "" {
			maxSizeMB := cfg.Log.MaxSize
			if maxSizeMB <= 0 {
				maxSizeMB = 10
			}
			rfw, err := xlog.NewRotatingWriter(cfg.Log.File, maxSizeMB)
			if err == nil {
				outputs = append(outputs, rfw)
			}
		}
		xlog.SetOutputs(outputs)

		res.UpdateConfig(cfg)

		dnsSrv.Configure(cfg.Server.ListenAddr, cfg.Server.ListenPort)
		dnsSrv.ConfigureEncrypted(cfg.Server.Encrypted)
		if cfg.Server.Enabled {
			if err := dnsSrv.Start(); err != nil {
				xlog.Error("DNS restart failed: %v", err)
			}
		}
		geoUpdater.Reconfigure(
			cfg.Geo.AutoUpdate,
			cfg.Geo.UpdateCron,
			cfg.Geo.GeositeURL,
			cfg.Geo.GeositeBackupURL,
			cfg.Geo.GeoipURL,
			cfg.Geo.GeoipBackupURL,
			cfg.Geo.AdFilterURL,
			cfg.Geo.AdFilterBackupURL,
		)
		geoUpdater.ConfigureFilters(cfg.Geo.FilterUpdateHours(), cfg.BuiltinAdFilterEnabled())
		geoUpdater.Start()
		if err := apiSrv.Start(cfg.API.Addr, cfg.API.Port); err != nil {
			xlog.Error("API restart failed: %v", err)
			return
		}

		launchWeb(cfg.Web)
		xlog.Info("LynxDNS restarted successfully")
	})
	if err := apiSrv.Start(cfg.API.Addr, cfg.API.Port); err != nil {
		xlog.Error("failed to start API server: %v", err)
		os.Exit(1)
	}

	launchWeb(cfg.Web)
	xlog.Info("LynxDNS started successfully")
	xlog.Info("  DNS: %s:%d (UDP/TCP)", cfg.Server.ListenAddr, cfg.Server.ListenPort)
	xlog.Info("  API: %s:%d", cfg.API.Addr, cfg.API.Port)

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	sig := <-sigCh

	xlog.Info("received signal %v, shutting down...", sig)

	geoUpdater.Stop()
	dnsSrv.Stop()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	webSrv.Stop(ctx)
	apiSrv.Stop(ctx)

	xlog.Info("LynxDNS stopped")
	stopHistory()
	xlog.Close()
}

func cliFail(err error) { fmt.Fprintln(os.Stderr, err); os.Exit(1) }

func offlineSettings(mode, path string, input io.Reader) error {
	if mode == "fill-dns" {
		return config.FillEmptyDNS(path)
	}
	m := config.NewManager(path)
	c, err := config.ReadValidated(path)
	if err != nil {
		return err
	}
	switch mode {
	case "get":
		c.API.Secret = ""
		return json.NewEncoder(os.Stdout).Encode(map[string]any{"server": c.Server, "api": c.API, "web": c.Web,
			"console_password_state": api.ConsolePasswordState(filepath.Join(filepath.Dir(path), "console"))})
	case "dnsmasq-target":
		target, err := dnsmasqTarget(c)
		if err == nil {
			_, err = fmt.Fprintln(os.Stdout, target)
		}
		return err
	case "set":
		var patch struct {
			Server *config.ServerConfig `json:"server"`
			API    *struct {
				Addr string `json:"addr"`
				Port int    `json:"port"`
			} `json:"api"`
			Web     *config.WebConfig `json:"web"`
			WebPort *int              `json:"web_port"`
		}
		dec := json.NewDecoder(io.LimitReader(input, 32768))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&patch); err != nil {
			return err
		}
		groups := map[string]any{}
		if patch.Server != nil {
			groups["server"] = patch.Server
		}
		if patch.API != nil {
			groups["api"] = map[string]any{"addr": patch.API.Addr, "port": patch.API.Port}
		}
		if web := patch.Web; web != nil {
			// An explicit listener replacement can clear HTTPS. Include empty and false
			// values so the YAML merge can clear TLS and reverse proxy settings.
			groups["web"] = map[string]any{"addr": web.Addr, "interface": web.Interface, "port": web.Port,
				"tls_cert": web.TLSCert, "tls_key": web.TLSKey, "proxy_https": web.ProxyHTTPS, "fixed_listener": web.FixedListener}
		}
		if patch.WebPort != nil {
			if patch.Web != nil {
				return fmt.Errorf("specify web or web_port, not both")
			}
			groups["web"] = map[string]any{"port": *patch.WebPort}
		}
		if len(groups) == 0 {
			return fmt.Errorf("no platform settings")
		}
		if err := m.Load(); err != nil {
			return err
		}
		return m.Update(groups)
	default:
		return fmt.Errorf("platform-settings must be get, set, fill-dns or dnsmasq-target")
	}
}
