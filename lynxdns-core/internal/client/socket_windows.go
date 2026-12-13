package client

import "golang.org/x/sys/windows"

// Windows reports Winsock errors on UDP connect, not syscall.ENOBUFS.
const noSocketBuffers = windows.WSAENOBUFS
