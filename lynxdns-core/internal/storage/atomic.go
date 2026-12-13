// Package storage provides durable replacement of configuration and rule files.
package storage

import (
	"io"
	"os"
	"path/filepath"
)

// StageFile writes and synchronizes a candidate in the destination directory.
// The caller owns it until Publish succeeds or Discard removes it.
func StageFile(path string, write func(io.Writer) error) (*StagedFile, error) {
	f, err := os.CreateTemp(filepath.Dir(path), ".lynxdns-*")
	if err != nil {
		return nil, err
	}
	stage := &StagedFile{name: f.Name(), destination: path}
	if err = write(f); err == nil {
		err = f.Sync()
	}
	if err == nil {
		var info os.FileInfo
		info, err = f.Stat()
		if err == nil {
			stage.Size = info.Size()
		}
	}
	closeErr := f.Close()
	if err != nil || closeErr != nil {
		stage.Discard()
		if err != nil {
			return nil, err
		}
		return nil, closeErr
	}
	return stage, nil
}

type StagedFile struct {
	name, destination string
	Size              int64
}

func (f *StagedFile) Discard() {
	if f != nil && f.name != "" {
		_ = os.Remove(f.name)
	}
}

// Publish returns whether rename committed, independently of whether directory
// synchronization succeeded. Callers must follow the on-disk state after rename.
func (f *StagedFile) Publish() (bool, error) {
	if err := os.Rename(f.name, f.destination); err != nil {
		return false, err
	}
	f.name = ""
	return true, syncDirectory(filepath.Dir(f.destination))
}

// PublishPrepared replaces a destination using an already synchronized file
// in the same directory.
func PublishPrepared(name, path string) (bool, error) {
	return (&StagedFile{name: name, destination: path}).Publish()
}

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
