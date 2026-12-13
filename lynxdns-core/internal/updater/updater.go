package updater

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	urlpkg "net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/robfig/cron/v3"

	"github.com/lynxdns/lynxdns-core/internal/filters"
	xgeodata "github.com/lynxdns/lynxdns-core/internal/geodata"
	xlog "github.com/lynxdns/lynxdns-core/internal/log"
	"github.com/lynxdns/lynxdns-core/internal/storage"
)

type Updater struct {
	mu          sync.RWMutex
	job         sync.Mutex
	adJob       sync.Mutex
	geoMgr      *xgeodata.Manager
	cron        *cron.Cron
	filterCron  *cron.Cron
	filterHours int
	adEnabled   bool
	revisions   map[string]uint64
	running     bool
	cfg         updaterConfig
	client      *http.Client
}

type updaterConfig struct {
	AutoUpdate        bool
	UpdateCron        string
	GeositeURL        string
	GeositeBackupURL  []string
	GeoipURL          string
	GeoipBackupURL    []string
	AdFilterURL       string
	AdFilterBackupURL []string
}

const (
	triggerManual    = "manual"
	triggerScheduled = "scheduled"
)

func New(geoMgr *xgeodata.Manager, autoUpdate bool, cronExpr string, geositeURL string, geositeBackupURL []string, geoipURL string, geoipBackupURL []string, adFilterURL string, adFilterBackupURL []string) *Updater {
	u := &Updater{
		revisions: make(map[string]uint64),
		geoMgr:    geoMgr,
		cfg: updaterConfig{
			AutoUpdate:        autoUpdate,
			UpdateCron:        cronExpr,
			GeositeURL:        geositeURL,
			GeositeBackupURL:  slices.Clone(geositeBackupURL),
			GeoipURL:          geoipURL,
			GeoipBackupURL:    slices.Clone(geoipBackupURL),
			AdFilterURL:       adFilterURL,
			AdFilterBackupURL: slices.Clone(adFilterBackupURL),
		},
		client: &http.Client{
			Timeout: 10 * time.Minute,
		},
	}

	u.configureGeoSchedule(autoUpdate, cronExpr)
	return u
}

func (u *Updater) configureGeoSchedule(autoUpdate bool, cronExpr string) {
	if u.cron != nil {
		u.cron.Stop()
		u.cron = nil
	}
	if autoUpdate && cronExpr != "" {
		u.cron = cron.New(cron.WithLocation(time.Local))
		_, err := u.cron.AddFunc(cronExpr, func() {
			xlog.Info("scheduled GeoIP/GeoSite update started")
			if err := u.updateTarget("geo", triggerScheduled); err != nil {
				xlog.Error("scheduled update failed: %v", err)
			}
		})
		if err != nil {
			xlog.Warn("invalid cron expression '%s': %v", cronExpr, err)
		} else if u.running {
			u.cron.Start()
		}
	}
}

func (u *Updater) Start() {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.running = true
	if u.cron != nil {
		u.cron.Start()
		xlog.Info("GeoIP/GeoSite auto-updater started (cron: %s)", u.cfg.UpdateCron)
	}
	if u.filterCron != nil {
		u.filterCron.Start()
	}
}

func (u *Updater) Stop() {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.running = false
	if u.cron != nil {
		u.cron.Stop()
		xlog.Info("GeoIP/GeoSite auto-updater stopped")
	}
	if u.filterCron != nil {
		u.filterCron.Stop()
	}
}

func (u *Updater) Reconfigure(autoUpdate bool, cronExpr string, geositeURL string, geositeBackupURL []string, geoipURL string, geoipBackupURL []string, adFilterURL string, adFilterBackupURL []string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	changed := autoUpdate != u.cfg.AutoUpdate || cronExpr != u.cfg.UpdateCron
	u.cfg.AutoUpdate = autoUpdate
	u.cfg.UpdateCron = cronExpr
	if u.cfg.GeositeURL != geositeURL || !slices.Equal(u.cfg.GeositeBackupURL, geositeBackupURL) {
		u.revisions["geosite"]++
	}
	if u.cfg.GeoipURL != geoipURL || !slices.Equal(u.cfg.GeoipBackupURL, geoipBackupURL) {
		u.revisions["geoip"]++
	}
	u.cfg.GeositeURL = geositeURL
	u.cfg.GeositeBackupURL = slices.Clone(geositeBackupURL)
	u.cfg.GeoipURL = geoipURL
	u.cfg.GeoipBackupURL = slices.Clone(geoipBackupURL)
	if u.cfg.AdFilterURL != adFilterURL || !slices.Equal(u.cfg.AdFilterBackupURL, adFilterBackupURL) {
		u.revisions["ad_filter"]++
	}
	u.cfg.AdFilterURL = adFilterURL
	u.cfg.AdFilterBackupURL = slices.Clone(adFilterBackupURL)

	if changed {
		u.configureGeoSchedule(autoUpdate, cronExpr)
	}
}

// ConfigureFilters changes only the filter schedule. Toggling the built-in
// list changes eligibility without resetting the next scheduled update.
func (u *Updater) ConfigureFilters(hours int, builtinEnabled bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.adEnabled = builtinEnabled
	if hours == u.filterHours {
		return
	}
	u.filterHours = hours
	if u.filterCron != nil {
		u.filterCron.Stop()
		u.filterCron = nil
	}
	if hours == 0 {
		return
	}
	u.filterCron = cron.New(cron.WithLocation(time.Local))
	u.filterCron.Schedule(cron.Every(time.Duration(hours)*time.Hour), cron.FuncJob(func() {
		if err := u.startFilterUpdates("", triggerScheduled); err != nil && !errors.Is(err, filters.ErrBusy) {
			xlog.Warn("scheduled DNS filter update: %v", err)
		}
	}))
	if u.running {
		u.filterCron.Start()
	}
}

// StartFilterUpdates refreshes enabled subscriptions and the built-in
// blocklist when relevant to this selection.
func (u *Updater) StartFilterUpdates(kind filters.Kind) error {
	return u.startFilterUpdates(kind, triggerManual)
}

func (u *Updater) startFilterUpdates(kind filters.Kind, trigger string) error {
	if store := u.geoMgr.FilterLists(); store != nil {
		if err := store.StartRefresh("", kind); err != nil {
			return err
		}
	}
	u.mu.RLock()
	updateBuiltin := u.adEnabled && u.cfg.AdFilterURL != "" && (kind == "" || kind == filters.Block)
	u.mu.RUnlock()
	if updateBuiltin {
		if err := u.startUpdate("ad_filter", trigger); err != nil && !errors.Is(err, ErrUpdateInProgress) {
			return err
		}
	}
	return nil
}

var ErrUpdateInProgress = errors.New("Geo data update already in progress")

var errGeoSourceChanged = errors.New("Geo 数据下载源已更改，请重新更新")
var errAdSourceChanged = errors.New("内置广告规则下载源已更改，请重新更新")

func (u *Updater) UpdateAll() error      { return u.UpdateTarget("all") }
func (u *Updater) UpdateGeosite() error  { return u.UpdateTarget("geosite") }
func (u *Updater) UpdateGeoip() error    { return u.UpdateTarget("geoip") }
func (u *Updater) UpdateAdFilter() error { return u.UpdateTarget("ad_filter") }

// StartUpdate publishes the queued cards before returning to the API caller.
func (u *Updater) StartUpdate(target string) error {
	return u.startUpdate(target, triggerManual)
}

func (u *Updater) startUpdate(target, trigger string) error {
	targets, release, err := u.prepareUpdate(target)
	if err != nil {
		return err
	}
	go func() {
		if err := u.runUpdate(targets, trigger, release); err != nil {
			xlog.Error("geo update failed for %s: %v", target, err)
		}
	}()
	return nil
}

func (u *Updater) prepareUpdate(target string) ([]string, func(), error) {
	target = strings.ToLower(target)
	var targets []string
	switch target {
	case "all":
		targets = []string{"geosite", "geoip", "ad_filter"}
	case "geo":
		targets = []string{"geosite", "geoip"}
	case "geosite", "geoip", "ad_filter":
		targets = []string{target}
	default:
		return nil, nil, fmt.Errorf("invalid update target: %s", target)
	}
	geo, ad := target != "ad_filter", target == "all" || target == "ad_filter"
	if geo && !u.job.TryLock() {
		return nil, nil, ErrUpdateInProgress
	}
	if ad && !u.adJob.TryLock() {
		if geo {
			u.job.Unlock()
		}
		return nil, nil, ErrUpdateInProgress
	}
	for _, key := range targets {
		u.geoMgr.SetProgress(key, &xgeodata.DownloadProgress{Target: key, Status: "pending"})
	}
	return targets, func() {
		if ad {
			u.adJob.Unlock()
		}
		if geo {
			u.job.Unlock()
		}
	}, nil
}

func (u *Updater) runUpdate(targets []string, trigger string, release func()) error {
	defer release()
	var errs []error
	for _, target := range targets {
		var urls []string
		var path string
		u.mu.RLock()
		switch target {
		case "geosite":
			urls = buildURLList(u.cfg.GeositeURL, u.cfg.GeositeBackupURL)
			path = u.geoMgr.GeositePath()
		case "geoip":
			urls = buildURLList(u.cfg.GeoipURL, u.cfg.GeoipBackupURL)
			path = u.geoMgr.GeoipPath()
		case "ad_filter":
			urls = buildURLList(u.cfg.AdFilterURL, u.cfg.AdFilterBackupURL)
			path = u.geoMgr.AdFilterPath()
		}
		revision := u.revisions[target]
		u.mu.RUnlock()

		install := func(staged string) error {
			commit := func() (bool, error) {
				u.mu.RLock()
				defer u.mu.RUnlock()
				if u.revisions[target] != revision {
					if target == "ad_filter" {
						return false, errAdSourceChanged
					}
					return false, errGeoSourceChanged
				}
				return storage.PublishPrepared(staged, path)
			}
			if target == "ad_filter" {
				return u.geoMgr.InstallAdFilter(staged, commit)
			}
			return u.geoMgr.InstallGeo(target, staged, commit)
		}
		if err := u.updateWithFailover(target, trigger, urls, path, install); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func buildURLList(primary string, backups []string) []string {
	urls := []string{primary}
	for _, b := range backups {
		if b != "" && b != primary {
			urls = append(urls, b)
		}
	}
	return urls
}

func (u *Updater) updateWithFailover(target, trigger string, urls []string, destPath string, install func(string) error) error {
	if len(urls) == 0 || urls[0] == "" {
		err := fmt.Errorf("%s URL not configured", target)
		u.geoMgr.AddHistory(xgeodata.UpdateHistoryEntry{
			Target:    target,
			Trigger:   trigger,
			Status:    "failed",
			Message:   err.Error(),
			Timestamp: time.Now(),
		})
		u.geoMgr.SetProgress(target, &xgeodata.DownloadProgress{Target: target, Status: "failed", Message: "未配置主下载源"})
		return err
	}

	var lastErr error
	totalSources := len(urls)

	for i, url := range urls {
		startTime := time.Now()

		u.geoMgr.SetProgress(target, &xgeodata.DownloadProgress{
			Target:      target,
			Status:      "downloading",
			URL:         url,
			SourceIndex: i + 1,
			SourceTotal: totalSources,
			Message:     fmt.Sprintf("正在从源 %d/%d 下载...", i+1, totalSources),
		})

		xlog.Info("downloading %s from %s (source %d/%d)", target, url, i+1, totalSources)

		if err := u.downloadWithProgress(target, url, destPath, i, totalSources, install); err != nil {
			lastErr = err
			xlog.Warn("%s download failed from %s: %v (source %d/%d)", target, url, err, i+1, totalSources)

			u.geoMgr.AddHistory(xgeodata.UpdateHistoryEntry{
				Target:    target,
				URL:       url,
				Trigger:   trigger,
				Status:    "failed",
				Message:   fmt.Sprintf("源 %d/%d 失败: %v", i+1, totalSources, err),
				Timestamp: time.Now(),
				Duration:  time.Since(startTime).Milliseconds(),
			})

			if errors.Is(err, errAdSourceChanged) || errors.Is(err, errGeoSourceChanged) {
				u.geoMgr.SetProgress(target, &xgeodata.DownloadProgress{Target: target, Status: "failed", Message: err.Error()})
				return err
			}
			if i < len(urls)-1 {
				xlog.Info("trying next backup source for %s", target)
				continue
			}
			break
		}

		u.geoMgr.AddHistory(xgeodata.UpdateHistoryEntry{
			Target:    target,
			URL:       url,
			Trigger:   trigger,
			Status:    "success",
			Message:   fmt.Sprintf("成功 (源 %d/%d)", i+1, totalSources),
			Timestamp: time.Now(),
			Duration:  time.Since(startTime).Milliseconds(),
		})

		u.geoMgr.SetProgress(target, &xgeodata.DownloadProgress{
			Target:      target,
			Status:      "completed",
			URL:         url,
			Percent:     100,
			SourceIndex: i + 1,
			SourceTotal: totalSources,
			Message:     "更新完成",
		})

		xlog.Info("%s updated successfully from %s", target, url)
		return nil
	}

	u.geoMgr.SetProgress(target, &xgeodata.DownloadProgress{
		Target:  target,
		Status:  "failed",
		Message: fmt.Sprintf("所有 %d 个源均失败", totalSources),
	})

	return fmt.Errorf("%s update failed: all %d sources exhausted, last error: %w", target, totalSources, lastErr)
}

func (u *Updater) UpdateTarget(target string) error {
	return u.updateTarget(target, triggerManual)
}

func (u *Updater) updateTarget(target, trigger string) error {
	targets, release, err := u.prepareUpdate(target)
	if err != nil {
		return err
	}
	return u.runUpdate(targets, trigger, release)
}

func (u *Updater) downloadWithProgress(target, url, destPath string, sourceIndex, sourceTotal int, install func(string) error) error {
	if err := u.geoMgr.EnsureDataDir(); err != nil {
		return err
	}

	parsed, err := urlpkg.Parse(url)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Hostname() == "" || parsed.User != nil {
		return fmt.Errorf("invalid HTTP(S) download URL")
	}
	resp, err := u.client.Get(url)
	if err != nil {
		return fmt.Errorf("download request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("server returned status %d", resp.StatusCode)
	}

	totalSize := resp.ContentLength
	if totalSize > xgeodata.MaxDataSize {
		return fmt.Errorf("download exceeds 64 MiB")
	}
	f, err := os.CreateTemp(filepath.Dir(destPath), ".lynxdns-download-*")
	if err != nil {
		return fmt.Errorf("failed to create temp file: %w", err)
	}

	tmpPath := f.Name()
	defer os.Remove(tmpPath)
	buf := make([]byte, 32*1024)
	var downloaded int64
	startTime := time.Now()
	lastProgressUpdate := time.Now()

	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			if downloaded+int64(n) > xgeodata.MaxDataSize {
				f.Close()
				return fmt.Errorf("download exceeds 64 MiB")
			}
			if _, writeErr := f.Write(buf[:n]); writeErr != nil {
				f.Close()
				os.Remove(tmpPath)
				return fmt.Errorf("failed to write file: %w", writeErr)
			}
			downloaded += int64(n)
		}

		now := time.Now()
		if now.Sub(lastProgressUpdate) >= 200*time.Millisecond || readErr != nil {
			lastProgressUpdate = now
			elapsed := now.Sub(startTime).Seconds()
			var speed int64
			if elapsed > 0 {
				speed = int64(float64(downloaded) / elapsed)
			}

			var percent int
			if totalSize > 0 {
				percent = int(downloaded * 100 / totalSize)
			} else {
				percent = -1
			}

			u.geoMgr.SetProgress(target, &xgeodata.DownloadProgress{
				Target:      target,
				Status:      "downloading",
				URL:         url,
				Percent:     percent,
				Downloaded:  downloaded,
				Total:       totalSize,
				SpeedBPS:    speed,
				SourceIndex: sourceIndex + 1,
				SourceTotal: sourceTotal,
				Message:     fmt.Sprintf("正在从源 %d/%d 下载...", sourceIndex+1, sourceTotal),
			})
		}

		if readErr != nil {
			if readErr == io.EOF {
				break
			}
			f.Close()
			os.Remove(tmpPath)
			return fmt.Errorf("download read error: %w", readErr)
		}
	}

	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	u.geoMgr.SetProgress(target, &xgeodata.DownloadProgress{
		Target:      target,
		Status:      "loading",
		URL:         url,
		Percent:     100,
		SourceIndex: sourceIndex + 1,
		SourceTotal: sourceTotal,
		Message:     "下载完成，正在加载数据...",
	})
	return install(tmpPath)
}
