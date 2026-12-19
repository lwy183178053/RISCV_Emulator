//go:build !windows

package vm

import (
	"os"

	"golang.org/x/sys/unix"
)

func resizeDisk(f *os.File, size int64) error {
	return f.Truncate(size)
}

func lockDisk(f *os.File) error {
	return unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
}
