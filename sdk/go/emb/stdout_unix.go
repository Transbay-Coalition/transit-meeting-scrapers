//go:build (darwin || dragonfly || freebsd || linux || netbsd || openbsd) && !emb_no_descriptor

package emb

import (
	"os"
	"syscall"
)

const movesDescriptor = true

// moveStdout makes file descriptor 1 a copy of standard error and returns
// the original standard output, or nil when the descriptors cannot be moved.
func moveStdout() *os.File {
	saved, err := syscall.Dup(1)
	if err != nil {
		return nil
	}
	syscall.CloseOnExec(saved)
	if err := dup2(2, 1); err != nil {
		syscall.Close(saved)
		return nil
	}
	return os.NewFile(uintptr(saved), "/dev/stdout")
}
