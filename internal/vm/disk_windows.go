package vm

import (
	"os"

	"golang.org/x/sys/windows"
)

// NTFS 上先标为稀疏文件，空白扇区无需预占整个虚拟硬盘的空间。
func resizeDisk(f *os.File, size int64) error {
	var n uint32
	err := windows.DeviceIoControl(windows.Handle(f.Fd()), windows.FSCTL_SET_SPARSE, nil, 0, nil, 0, &n, nil)
	if err != nil && err != windows.ERROR_INVALID_FUNCTION && err != windows.ERROR_NOT_SUPPORTED {
		return err
	}
	return f.Truncate(size)
}

// 锁跟随打开的文件句柄，退出后由系统释放，不留下锁文件。
func lockDisk(f *os.File) error {
	const flags = windows.LOCKFILE_EXCLUSIVE_LOCK | windows.LOCKFILE_FAIL_IMMEDIATELY
	return windows.LockFileEx(windows.Handle(f.Fd()), flags, 0, 1, 0, &windows.Overlapped{})
}
