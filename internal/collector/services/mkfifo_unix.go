//go:build unix

package services

import "syscall"

// mkfifo creates a named pipe at path (test support; unix builds).
func mkfifo(path string) error {
	return syscall.Mkfifo(path, 0o644)
}
