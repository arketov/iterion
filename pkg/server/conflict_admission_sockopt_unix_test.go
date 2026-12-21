//go:build unix

package server

import "syscall"

// setSocketRcvBuf shrinks a socket's receive buffer (the fd is an int here).
func setSocketRcvBuf(fd uintptr, size int) error {
	return syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_RCVBUF, size)
}
