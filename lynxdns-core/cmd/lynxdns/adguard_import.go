package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/lynxdns/lynxdns-core/internal/config"
)

func importAdGuardProfile(source, destination string, listeners bool) error {
	if source == "" {
		return fmt.Errorf("specify -import-adguard with the source YAML file")
	}
	f, err := os.Open(source)
	if err != nil {
		return err
	}
	defer f.Close()
	var plan *config.AdGuardImport
	if listeners {
		plan, err = config.PreviewAdGuardWithListeners(f, filepath.Dir(source))
	} else {
		plan, err = config.PreviewAdGuard(f)
	}
	if err != nil {
		return err
	}
	var path string
	if destination != "" {
		path, err = plan.WriteNewProfile(destination)
		if err != nil {
			return err
		}
	}
	return json.NewEncoder(os.Stdout).Encode(struct {
		*config.AdGuardImport
		ConfigPath string `json:"config_path,omitempty"`
	}{plan, path})
}
