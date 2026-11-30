//go:build linux

package programupdate

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const initPath = "/etc/init.d/lynxdns"

func (s Service) lock() (io.Closer, error) {
	if err := os.MkdirAll(s.Dir, 0700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(s.Dir, "lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EAGAIN) || errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, errBusy
		}
		return nil, err
	}
	return f, nil
}
func (s Service) launch(id string) error {
	cmd := exec.Command(s.Executable, "-config", s.Config, "-update-run", id)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}
func copyReplace(src, dest string, mode os.FileMode) error {
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() || st.Size() > maxBinary {
		return errors.New("invalid source file")
	}
	dir := filepath.Dir(dest)
	tmp, err := os.CreateTemp(dir, ".lynxdns-update-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	if err = tmp.Chmod(mode); err != nil {
		return err
	}
	if _, err = io.Copy(tmp, f); err != nil {
		return err
	}
	if err = tmp.Sync(); err != nil {
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	if err = os.Rename(tmp.Name(), dest); err != nil {
		return err
	}
	return syncDirectory(dir)
}
func syncDirectory(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}
func runBounded(wait time.Duration, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	return exec.CommandContext(ctx, name, args...).Output()
}
func callInit(action string) error {
	_, err := runBounded(20*time.Second, initPath, action)
	return err
}
func waitHealthy(path, v, b string) bool {
	for i := 0; i < 12; i++ {
		if CheckHealth(path, v, b) {
			return true
		}
		time.Sleep(time.Second)
	}
	return false
}
func (s Service) Run(id string) error {
	if _, err := s.Settings(); err != nil {
		return err
	}
	// Start waits for the request's lock to be released before acquiring it.
	var l io.Closer
	var err error
	for i := 0; i < 25; i++ {
		l, err = s.lock()
		if err == nil {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if err != nil {
		return err
	}
	defer l.Close()
	j, err := s.Latest()
	if err != nil || j.ID != id || j.Phase != "queued" {
		return errors.New("未找到排队中的更新任务")
	}
	set := func(phase, message string) error { j.Phase = phase; j.Message = message; return s.write(j) }
	fail := func(e error) error { _ = set("failed", e.Error()); return e }
	defer s.prune()
	previous := filepath.Join(s.Dir, "previous")
	restore := filepath.Join(s.Dir, "restore")
	restoreConfig := filepath.Join(s.Dir, "restore-config")
	candidate := filepath.Join(s.Dir, "candidate")
	defer os.Remove(candidate)
	source := previous
	targetVersion, targetBuild := j.Version, j.Build
	if j.Action == "update" {
		if err = set("downloading", ""); err != nil {
			return err
		}
		var size int64
		var lastWrite time.Time
		report := func(downloaded, total int64) {
			if size > 0 {
				total = size
			}
			if total <= 0 {
				return
			}
			j.Downloaded = min(downloaded, total)
			j.Total = total
			if time.Since(lastWrite) >= time.Second || downloaded >= total {
				lastWrite = time.Now()
				_ = s.write(j)
			}
		}
		u, t, r, e := s.target(report)
		size = r.Size
		if e != nil {
			return fail(e)
		}
		if r.Version != j.Version || r.Build != j.Build || !newer(r.Version, s.Current) {
			return fail(errors.New("已验证版本变化，请重新检查"))
		}
		var space syscall.Statfs_t
		if syscall.Statfs(s.Dir, &space) != nil || uint64(space.Bavail)*uint64(space.Bsize) < uint64(r.Size)*4+8<<20 {
			return fail(errors.New("空间不足，无法暂存和回滚"))
		}
		if _, _, e = u.DownloadTarget(t, candidate, ""); e != nil {
			return fail(e)
		}
		if e = os.Chmod(candidate, 0700); e != nil {
			return fail(e)
		}
		source = candidate
	} else {
		targetVersion, targetBuild = "", ""
		if !s.RollbackAvailable() {
			return fail(errors.New("没有可回滚版本"))
		}
	}
	if err = set("validating", ""); err != nil {
		return err
	}
	if j.Action == "update" {
		if data, e := runBounded(8*time.Second, source, "-version"); e != nil || strings.TrimSpace(string(data)) != "LynxDNS v"+targetVersion {
			return fail(errors.New("二进制版本校验失败"))
		}
	}
	if _, e := runBounded(8*time.Second, source, "-config", s.Config, "-check-config"); e != nil {
		return fail(errors.New("候选版本无法读取现有配置"))
	}
	if err = set("backing_up", ""); err != nil {
		return err
	}
	if e := copyReplace(s.Executable, restore, 0700); e != nil {
		return fail(e)
	}
	if e := copyReplace(s.Config, restoreConfig, 0600); e != nil {
		return fail(e)
	}
	if err = set("switching", ""); err != nil {
		return err
	}
	if err = callInit("stop"); err == nil {
		err = copyReplace(source, s.Executable, 0755)
	}
	if err == nil {
		err = callInit("start")
	}
	if err == nil {
		err = set("checking", "")
	}
	if err == nil && waitHealthy(s.Config, targetVersion, targetBuild) {
		if j.Action == "update" {
			if e := copyReplace(restore, previous, 0700); e != nil {
				return s.restoreRunning(j, e)
			}
		} else {
			_ = os.Remove(previous)
		}
		result := set("success", "")
		if result == nil {
			_ = os.Remove(restore)
			_ = os.Remove(restoreConfig)
		}
		return result
	}
	if err == nil {
		err = errors.New("新版未通过核心或 DNS 健康检查")
	}
	return s.restoreRunning(j, err)
}
func (s Service) restoreFiles() error {
	if err := copyReplace(filepath.Join(s.Dir, "restore"), s.Executable, 0755); err != nil {
		return err
	}
	return copyReplace(filepath.Join(s.Dir, "restore-config"), s.Config, 0600)
}
func (s Service) restoreRunning(j Job, reason error) error {
	j.Phase = "restoring"
	j.Message = reason.Error()
	_ = s.write(j)
	_ = callInit("stop")
	err := s.restoreFiles()
	if err == nil {
		err = callInit("start")
	}
	if err == nil && !waitHealthy(s.Config, s.Current, "") {
		err = errors.New("旧版本健康检查失败")
	}
	if err != nil {
		j.Phase = "recovery_failed"
		j.Message = fmt.Sprintf("%v：%v", reason, err)
	} else {
		j.Phase = "rolled_back"
	}
	return s.write(j)
}
func (s Service) Recover() error {
	initial, err := s.Latest()
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	switch initial.Phase {
	case "queued", "downloading", "validating", "backing_up", "switching", "checking", "restoring", "recovery_failed":
	default:
		return nil
	}
	l, err := s.lock()
	if errors.Is(err, errBusy) {
		return nil
	}
	if err != nil {
		return err
	}
	defer l.Close()
	j, err := s.Latest()
	if err != nil {
		return err
	}
	switch j.Phase {
	case "queued", "downloading", "validating", "backing_up":
		j.Phase = "failed"
		j.Message = "更新在切换前中断，旧版本继续运行"
	case "switching", "checking", "restoring", "recovery_failed":
		if err = s.restoreFiles(); err != nil {
			return err
		}
		j.Phase = "rolled_back"
		j.Message = "启动时恢复了未提交升级的旧版本"
	default:
		return nil
	}
	if err := s.write(j); err != nil {
		return err
	}
	_ = os.Remove(filepath.Join(s.Dir, "restore"))
	_ = os.Remove(filepath.Join(s.Dir, "restore-config"))
	_ = os.Remove(filepath.Join(s.Dir, "candidate"))
	return nil
}
