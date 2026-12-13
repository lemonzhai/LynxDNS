package resolver

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/lynxdns/lynxdns-core/internal/config"
	"github.com/lynxdns/lynxdns-core/internal/storage"
)

const registryFilename = "service-registry.json"

func (r *Resolver) Registry() *config.ServiceRegistry { return r.registry.Load() }
func (r *Resolver) Services() []config.ServiceInfo {
	if !r.getConfig().Advanced.Discovery.ExtendedServices {
		return config.ServiceCatalog()
	}
	return r.Registry().Catalog()
}
func (r *Resolver) LoadRegistry(dir string) error {
	r.registryMu.Lock()
	defer r.registryMu.Unlock()
	file, err := os.Open(filepath.Join(dir, registryFilename))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer file.Close()
	stat, err := file.Stat()
	if err != nil {
		return err
	}
	if !stat.Mode().IsRegular() || stat.Size() > config.RegistryLimit {
		return errors.New("oversize or invalid service directory")
	}
	content, err := io.ReadAll(io.LimitReader(file, config.RegistryLimit+1))
	if err != nil {
		return err
	}
	d, err := config.CompileServiceRegistry(content, stat.ModTime())
	if err != nil {
		return err
	}
	r.registry.Store(d)
	return nil
}
func (r *Resolver) UpdateRegistry(ctx context.Context, dir string) error {
	if !r.registryMu.TryLock() {
		return errors.New("registry update is in progress")
	}
	defer r.registryMu.Unlock()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, config.ServiceRegistryURL, nil)
	if err != nil {
		return err
	}
	client := http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.ContentLength > config.RegistryLimit {
		return errors.New("unexpected registry HTTP response")
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, config.RegistryLimit+1))
	if err != nil {
		return err
	}
	return r.publishRegistry(dir, data)
}
func (r *Resolver) publishRegistry(dir string, data []byte) error {
	d, err := config.CompileServiceRegistry(data, time.Now())
	if err != nil {
		return err
	}
	if err = storage.WriteFile(filepath.Join(dir, registryFilename), data); err != nil {
		return err
	}
	r.registry.Store(d)
	return nil
}
