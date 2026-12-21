//go:build windows

package server

import "syscall"

// setSocketRcvBuf shrinks a socket's receive buffer (the fd is a Handle here).
func setSocketRcvBuf(fd uintptr, size int) error {
	return syscall.SetsockoptInt(syscall.Handle(fd), syscall.SOL_SOCKET, syscall.SO_RCVBUF, size)
}
