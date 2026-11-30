// Package storage provides durable replacement of configuration and rule files.
package storage

import (
	"os"
	"path/filepath"
)

func WriteFile(path string, data []byte) error {
	return writeFile(path, data, os.Rename)
}

// CreateFile publishes a complete file without replacing an existing one.
func CreateFile(path string, data []byte) error {
	return writeFile(path, data, os.Link)
}

func writeFile(path string, data []byte, publish func(string, string) error) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".lynxdns-*")
	if err != nil {
		return err
	}
	name := f.Name()
	defer os.Remove(name)
	if err = f.Chmod(0600); err == nil {
		_, err = f.Write(data)
	}
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return publish(name, path)
}
