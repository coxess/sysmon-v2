//go:build !unix

package services

import "errors"

// mkfifo is unavailable on this platform; the FIFO test skips itself.
func mkfifo(path string) error {
	return errors.New("mkfifo unsupported on this platform")
}
