//go:build !windows

package client

import "syscall"

const noSocketBuffers = syscall.ENOBUFS
