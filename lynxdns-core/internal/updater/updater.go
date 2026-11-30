package updater

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	urlpkg "net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/robfig/cron/v3"

	xgeodata "github.com/lynxdns/lynxdns-core/internal/geodata"
	xlog "github.com/lynxdns/lynxdns-core/internal/log"
)

type Updater struct {
	mu     sync.RWMutex
	job    sync.Mutex
	geoMgr *xgeodata.Manager
	cron   *cron.Cron
	cfg    updaterConfig
	client *http.Client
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

func New(geoMgr *xgeodata.Manager, autoUpdate bool, cronExpr string, geositeURL string, geositeBackupURL []string, geoipURL string, geoipBackupURL []string, adFilterURL string, adFilterBackupURL []string) *Updater {
	u := &Updater{
		geoMgr: geoMgr,
		cfg: updaterConfig{
			AutoUpdate:        autoUpdate,
			UpdateCron:        cronExpr,
			GeositeURL:        geositeURL,
			GeositeBackupURL:  geositeBackupURL,
			GeoipURL:          geoipURL,
			GeoipBackupURL:    geoipBackupURL,
			AdFilterURL:       adFilterURL,
			AdFilterBackupURL: adFilterBackupURL,
		},
		client: &http.Client{
			Timeout: 10 * time.Minute,
		},
	}

	if autoUpdate && cronExpr != "" {
		u.cron = cron.New(cron.WithLocation(time.Local))
		_, err := u.cron.AddFunc(cronExpr, func() {
			xlog.Info("scheduled GeoIP/GeoSite update started")
			if err := u.UpdateAll(); err != nil {
				xlog.Error("scheduled update failed: %v", err)
			}
		})
		if err != nil {
			xlog.Warn("invalid cron expression '%s': %v", cronExpr, err)
		}
	}

	return u
}

func (u *Updater) Start() {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.cron != nil {
		u.cron.Start()
		xlog.Info("GeoIP/GeoSite auto-updater started (cron: %s)", u.cfg.UpdateCron)
	}
}

func (u *Updater) Stop() {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.cron != nil {
		u.cron.Stop()
		xlog.Info("GeoIP/GeoSite auto-updater stopped")
	}
}

func (u *Updater) Reconfigure(autoUpdate bool, cronExpr string, geositeURL string, geositeBackupURL []string, geoipURL string, geoipBackupURL []string, adFilterURL string, adFilterBackupURL []string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.cron != nil {
		u.cron.Stop()
		u.cron = nil
	}

	u.cfg.AutoUpdate = autoUpdate
	u.cfg.UpdateCron = cronExpr
	u.cfg.GeositeURL = geositeURL
	u.cfg.GeositeBackupURL = geositeBackupURL
	u.cfg.GeoipURL = geoipURL
	u.cfg.GeoipBackupURL = geoipBackupURL
	u.cfg.AdFilterURL = adFilterURL
	u.cfg.AdFilterBackupURL = adFilterBackupURL

	if autoUpdate && cronExpr != "" {
		u.cron = cron.New(cron.WithLocation(time.Local))
		_, err := u.cron.AddFunc(cronExpr, func() {
			xlog.Info("scheduled GeoIP/GeoSite update started")
			if err := u.UpdateAll(); err != nil {
				xlog.Error("scheduled update failed: %v", err)
			}
		})
		if err != nil {
			xlog.Warn("invalid cron expression '%s': %v", cronExpr, err)
		} else {
			u.cron.Start()
			xlog.Info("GeoIP/GeoSite auto-updater reconfigured (cron: %s)", cronExpr)
		}
	} else {
		xlog.Info("GeoIP/GeoSite auto-updater disabled")
	}
}

var ErrUpdateInProgress = errors.New("Geo data update already in progress")

func (u *Updater) UpdateAll() error      { return u.UpdateTarget("all") }
func (u *Updater) UpdateGeosite() error  { return u.UpdateTarget("geosite") }
func (u *Updater) UpdateGeoip() error    { return u.UpdateTarget("geoip") }
func (u *Updater) UpdateAdFilter() error { return u.UpdateTarget("ad_filter") }

// StartUpdate publishes the queued cards before returning to the API caller.
func (u *Updater) StartUpdate(target string) error {
	targets, err := u.prepareUpdate(target)
	if err != nil {
		return err
	}
	go func() {
		if err := u.runUpdate(targets); err != nil {
			xlog.Error("geo update failed for %s: %v", target, err)
		}
	}()
	return nil
}

func (u *Updater) prepareUpdate(target string) ([]string, error) {
	var targets []string
	switch strings.ToLower(target) {
	case "all":
		targets = []string{"geosite", "geoip", "ad_filter"}
	case "geosite", "geoip", "ad_filter":
		targets = []string{strings.ToLower(target)}
	default:
		return nil, fmt.Errorf("invalid update target: %s", target)
	}
	if !u.job.TryLock() {
		return nil, ErrUpdateInProgress
	}
	for _, key := range targets {
		u.geoMgr.SetProgress(key, &xgeodata.DownloadProgress{Target: key, Status: "pending"})
	}
	return targets, nil
}

func (u *Updater) runUpdate(targets []string) error {
	defer u.job.Unlock()
	var errs []error
	for _, target := range targets {
		var urls []string
		var path string
		var load func(string) error
		u.mu.RLock()
		switch target {
		case "geosite":
			urls = buildURLList(u.cfg.GeositeURL, u.cfg.GeositeBackupURL)
			path, load = u.geoMgr.GeositePath(), u.geoMgr.LoadGeosite
		case "geoip":
			urls = buildURLList(u.cfg.GeoipURL, u.cfg.GeoipBackupURL)
			path, load = u.geoMgr.GeoipPath(), u.geoMgr.LoadGeoip
		case "ad_filter":
			urls = buildURLList(u.cfg.AdFilterURL, u.cfg.AdFilterBackupURL)
			path, load = u.geoMgr.AdFilterPath(), u.geoMgr.LoadAdFilter
		}
		u.mu.RUnlock()
		if err := u.updateWithFailover(target, urls, path, load); err != nil {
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

func (u *Updater) updateWithFailover(target string, urls []string, destPath string, loadFunc func(string) error) error {
	if len(urls) == 0 || urls[0] == "" {
		err := fmt.Errorf("%s URL not configured", target)
		u.geoMgr.SetProgress(target, &xgeodata.DownloadProgress{Target: target, Status: "failed", Message: "未配置主下载源"})
		u.geoMgr.AddHistory(xgeodata.UpdateHistoryEntry{
			Target:    target,
			Status:    "failed",
			Message:   err.Error(),
			Timestamp: time.Now(),
		})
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

		if err := u.downloadWithProgress(target, url, destPath, i, totalSources); err != nil {
			lastErr = err
			xlog.Warn("%s download failed from %s: %v (source %d/%d)", target, url, err, i+1, totalSources)

			u.geoMgr.AddHistory(xgeodata.UpdateHistoryEntry{
				Target:    target,
				URL:       url,
				Status:    "failed",
				Message:   fmt.Sprintf("源 %d/%d 失败: %v", i+1, totalSources, err),
				Timestamp: time.Now(),
				Duration:  time.Since(startTime).Milliseconds(),
			})

			if i < len(urls)-1 {
				xlog.Info("trying next backup source for %s", target)
				continue
			}
			break
		}

		u.geoMgr.SetProgress(target, &xgeodata.DownloadProgress{
			Target:      target,
			Status:      "loading",
			URL:         url,
			Percent:     100,
			SourceIndex: i + 1,
			SourceTotal: totalSources,
			Message:     "下载完成，正在加载数据...",
		})

		if err := loadFunc(destPath); err != nil {
			lastErr = err
			u.geoMgr.AddHistory(xgeodata.UpdateHistoryEntry{
				Target:    target,
				URL:       url,
				Status:    "failed",
				Message:   fmt.Sprintf("加载失败: %v", err),
				Timestamp: time.Now(),
				Duration:  time.Since(startTime).Milliseconds(),
			})

			if i < len(urls)-1 {
				xlog.Info("load failed, trying next backup source for %s", target)
				continue
			}
			break
		}

		u.geoMgr.AddHistory(xgeodata.UpdateHistoryEntry{
			Target:    target,
			URL:       url,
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
	targets, err := u.prepareUpdate(target)
	if err != nil {
		return err
	}
	return u.runUpdate(targets)
}

func (u *Updater) downloadWithProgress(target string, url string, destPath string, sourceIndex int, sourceTotal int) error {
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
	if err := xgeodata.ValidateFile(target, tmpPath); err != nil {
		return fmt.Errorf("download validation failed: %w", err)
	}

	if err := os.Rename(tmpPath, destPath); err != nil {
		os.Remove(tmpPath)
		return fmt.Errorf("failed to rename temp file: %w", err)
	}

	return nil
}
