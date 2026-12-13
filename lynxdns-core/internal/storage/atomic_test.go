package storage

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestStageFailureLeavesPreviousFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "active")
	if err := WriteFile(path, []byte("old index")); err != nil {
		t.Fatal(err)
	}
	_, err := StageFile(path, func(w io.Writer) error {
		_, _ = io.WriteString(w, "partial candidate")
		return syscall.ENOSPC
	})
	if !errors.Is(err, syscall.ENOSPC) {
		t.Fatalf("expected disk full, got %v", err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "old index" {
		t.Fatalf("previous index changed: %q, %v", data, err)
	}
}
