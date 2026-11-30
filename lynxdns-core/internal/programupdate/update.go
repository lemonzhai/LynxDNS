package programupdate

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/lynxdns/lynxdns-core/internal/storage"
	"github.com/theupdateframework/go-tuf/v2/metadata"
	tufconfig "github.com/theupdateframework/go-tuf/v2/metadata/config"
	"github.com/theupdateframework/go-tuf/v2/metadata/updater"
)

const maxBinary = 48 << 20

var errBusy = errors.New("已有更新任务或正在检查")

var ids = regexp.MustCompile(`^[a-f0-9]{32}$`)
var versions = regexp.MustCompile(`^(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})$`)

type Settings struct {
	Repository string `json:"repository"`
}
type Release struct {
	Version  string `json:"version"`
	Platform string `json:"platform"`
	Notes    string `json:"notes"`
	Size     int64  `json:"size"`
	Format   int    `json:"format"`
	Build    string `json:"build"`
}
type Job struct {
	Downloaded int64     `json:"downloaded_bytes,omitempty"`
	Total      int64     `json:"total_bytes,omitempty"`
	ID         string    `json:"id"`
	Action     string    `json:"action"`
	Version    string    `json:"version"`
	Build      string    `json:"build,omitempty"`
	Phase      string    `json:"phase"`
	Message    string    `json:"message,omitempty"`
	Updated    time.Time `json:"updated"`
}
type Service struct {
	Dir        string
	Config     string
	Executable string
	Current    string
}

func (s Service) Platform() string { return runtime.GOOS + "-" + runtime.GOARCH }
func (s Service) Settings() (Settings, error) {
	var settings Settings
	if runtime.GOOS != "linux" || (runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64") || filepath.Clean(s.Executable) != "/etc/lynxdns/lynxdns" || filepath.Clean(s.Config) != "/etc/lynxdns/config.yaml" {
		return settings, errors.New("当前安装由本机部署工具更新")
	}
	if _, err := os.Stat("/etc/openwrt_release"); err != nil {
		return settings, errors.New("当前安装由本机部署工具更新")
	}
	data, err := os.ReadFile(filepath.Join(s.Dir, "settings.json"))
	if err != nil {
		return settings, errors.New("尚未配置受信的更新源")
	}
	if err = json.Unmarshal(data, &settings); err != nil {
		return settings, errors.New("更新源配置无效")
	}
	u, err := url.Parse(settings.Repository)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return settings, errors.New("更新源必须为 HTTPS")
	}
	return settings, nil
}
func (s Service) tuf(progress func(int64, int64)) (*updater.Updater, error) {
	settings, err := s.Settings()
	if err != nil {
		return nil, err
	}
	root, err := os.ReadFile(filepath.Join(s.Dir, "root.json"))
	if err != nil {
		return nil, errors.New("未安装受信的发行根")
	}
	c, err := tufconfig.New(strings.TrimRight(settings.Repository, "/")+"/metadata", root)
	if err != nil {
		return nil, err
	}
	c.RemoteTargetsURL = strings.TrimRight(settings.Repository, "/") + "/targets/"
	c.LocalMetadataDir = filepath.Join(s.Dir, "metadata")
	c.LocalTargetsDir = filepath.Join(s.Dir, "targets")
	origin, _ := url.Parse(settings.Repository)
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12}
	if pem, err := os.ReadFile(filepath.Join(s.Dir, "repository-ca.pem")); err == nil {
		roots := x509.NewCertPool()
		if !roots.AppendCertsFromPEM(pem) {
			return nil, errors.New("发行源 CA 证书无效")
		}
		transport.TLSClientConfig.RootCAs = roots
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	err = c.SetDefaultFetcherHTTPClient(&http.Client{Timeout: 25 * time.Second, Transport: downloadTransport{base: transport, progress: progress}, CheckRedirect: func(r *http.Request, p []*http.Request) error {
		if len(p) > 3 || r.URL.Scheme != "https" || !strings.EqualFold(r.URL.Host, origin.Host) {
			return errors.New("不允许重定向到不同的发行主机")
		}
		return nil
	}})
	if err != nil {
		return nil, err
	}
	return updater.New(c)
}
func (s Service) target(progress func(int64, int64)) (*updater.Updater, *metadata.TargetFiles, Release, error) {
	u, err := s.tuf(progress)
	if err != nil {
		return nil, nil, Release{}, err
	}
	path := "openwrt/" + s.Platform() + "/lynxdns"
	target, err := u.GetTargetInfo(path)
	if err != nil {
		return nil, nil, Release{}, err
	}
	if target.Custom == nil || target.Length <= 0 || target.Length > maxBinary {
		return nil, nil, Release{}, errors.New("发行文件大小或元数据无效")
	}
	var r Release
	if json.Unmarshal(*target.Custom, &r) != nil || r.Platform != s.Platform() || r.Format != 1 || !versions.MatchString(r.Version) || len(r.Build) == 0 || len(r.Build) > 80 {
		return nil, nil, Release{}, errors.New("发行平台、格式或版本无效")
	}
	r.Size = target.Length
	return u, target, r, nil
}
func (s Service) Check() (Release, bool, error) {
	l, err := s.lock()
	if err != nil {
		return Release{}, false, err
	}
	defer l.Close()
	_, _, r, err := s.target(nil)
	if err != nil {
		return r, false, err
	}
	if !versions.MatchString(s.Current) {
		return r, false, errors.New("当前版本不支持在线比较")
	}
	return r, newer(r.Version, s.Current), nil
}
func newer(a, b string) bool {
	if !versions.MatchString(a) || !versions.MatchString(b) {
		return false
	}
	x, y := strings.Split(a, "."), strings.Split(b, ".")
	for i := range x {
		p, _ := strconv.Atoi(x[i])
		q, _ := strconv.Atoi(y[i])
		if p != q {
			return p > q
		}
	}
	return false
}
func (s Service) Read(id string) (Job, error) {
	var j Job
	if !ids.MatchString(id) {
		return j, os.ErrNotExist
	}
	data, err := os.ReadFile(filepath.Join(s.Dir, "job-"+id+".json"))
	if err != nil {
		return j, err
	}
	return j, json.Unmarshal(data, &j)
}
func (s Service) Latest() (Job, error) {
	d, e := os.ReadFile(filepath.Join(s.Dir, "latest"))
	if e != nil {
		return Job{}, e
	}
	return s.Read(string(d))
}
func (s Service) write(j Job) error {
	j.Updated = time.Now().UTC()
	data, err := json.Marshal(j)
	if err != nil {
		return err
	}
	return writeDurable(filepath.Join(s.Dir, "job-"+j.ID+".json"), data)
}
func (s Service) History() []Job {
	out := []Job{}
	entries, _ := os.ReadDir(s.Dir)
	for _, entry := range entries {
		n := entry.Name()
		if strings.HasPrefix(n, "job-") && strings.HasSuffix(n, ".json") {
			j, err := s.Read(strings.TrimSuffix(strings.TrimPrefix(n, "job-"), ".json"))
			if err == nil {
				out = append(out, j)
			}
		}
	}
	for i := 1; i < len(out); i++ {
		for k := i; k > 0 && out[k].Updated.After(out[k-1].Updated); k-- {
			out[k], out[k-1] = out[k-1], out[k]
		}
	}
	return out[:min(len(out), 20)]
}
func (s Service) prune() {
	entries, _ := os.ReadDir(s.Dir)
	if len(entries) < 25 {
		return
	}
	kept := map[string]bool{}
	for _, j := range s.History() {
		kept["job-"+j.ID+".json"] = true
	}
	for _, e := range entries {
		n := e.Name()
		if !kept[n] && strings.HasPrefix(n, "job-") && strings.HasSuffix(n, ".json") && ids.MatchString(n[4:len(n)-5]) {
			_ = os.Remove(filepath.Join(s.Dir, n))
		}
	}
}
func (s Service) RollbackAvailable() bool {
	st, err := os.Stat(filepath.Join(s.Dir, "previous"))
	return err == nil && st.Mode().IsRegular()
}
func (s Service) Start(id, action, version, build string) (Job, error) {
	if _, err := s.Settings(); err != nil {
		return Job{}, err
	}
	l, err := s.lock()
	if err != nil {
		return Job{}, err
	}
	defer l.Close()
	if !ids.MatchString(id) || (action != "update" && action != "rollback") {
		return Job{}, errors.New("任务无效")
	}
	if last, e := s.Latest(); e == nil && last.Phase == "queued" && time.Since(last.Updated) < time.Minute {
		return Job{}, errors.New("已有更新任务")
	}
	if action == "update" && (!newer(version, s.Current) || build == "" || len(build) > 80) {
		return Job{}, errors.New("无可用的升级版本")
	}
	if action == "rollback" && !s.RollbackAvailable() {
		return Job{}, errors.New("没有可回滚版本")
	}
	j := Job{ID: id, Action: action, Version: version, Build: build, Phase: "queued"}
	if err := s.write(j); err != nil {
		return Job{}, err
	}
	if err := writeDurable(filepath.Join(s.Dir, "latest"), []byte(id)); err != nil {
		return Job{}, err
	}
	if err := s.launch(id); err != nil {
		j.Phase = "failed"
		j.Message = "无法启动更新执行器"
		_ = s.write(j)
		return j, fmt.Errorf("%s: %w", j.Message, err)
	}
	return j, nil
}

func writeDurable(path string, data []byte) error {
	if err := storage.WriteFile(path, data); err != nil {
		return err
	}
	return syncDirectory(filepath.Dir(path))
}

type downloadTransport struct {
	base     http.RoundTripper
	progress func(int64, int64)
}

func (d downloadTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	response, err := d.base.RoundTrip(r)
	if err == nil && response.StatusCode == 200 && d.progress != nil && strings.Contains(r.URL.Path, "/targets/") {
		response.Body = &downloadReader{ReadCloser: response.Body, total: response.ContentLength, progress: d.progress}
	}
	return response, err
}

type downloadReader struct {
	io.ReadCloser
	spent, total int64
	progress     func(int64, int64)
}

func (d *downloadReader) Read(buf []byte) (int, error) {
	n, err := d.ReadCloser.Read(buf)
	d.spent += int64(n)
	if n > 0 {
		d.progress(d.spent, d.total)
	}
	return n, err
}

func ActivePhase(phase string) bool {
	switch phase {
	case "queued", "downloading", "validating", "backing_up", "switching", "checking", "restoring":
		return true
	}
	return false
}
func (s Service) Active() bool { j, err := s.Latest(); return err == nil && ActivePhase(j.Phase) }
