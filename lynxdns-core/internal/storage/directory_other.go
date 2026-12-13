//go:build !unix

package storage

// File contents are already synchronized before replacement. Ordinary directory
// handles do not offer a portable Sync operation on these platforms.
func syncDirectory(string) error { return nil }
