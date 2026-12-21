package cpu

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var flushICache = windows.NewLazySystemDLL("kernel32.dll").NewProc("FlushInstructionCache")

func allocCode(n int) ([]byte, error) {
	p, err := windows.VirtualAlloc(0, uintptr(n), windows.MEM_COMMIT|windows.MEM_RESERVE, windows.PAGE_READWRITE)
	if err != nil {
		return nil, err
	}
	// VirtualAlloc 返回的是由系统管理的非 Go 地址，直到 VirtualFree 才释放。
	return unsafe.Slice(*(**byte)(unsafe.Pointer(&p)), n), nil
}

func protectCode(p []byte, executable bool) error {
	prot := uint32(windows.PAGE_READWRITE)
	if executable {
		prot = windows.PAGE_EXECUTE_READ
	}
	addr, size := uintptr(unsafe.Pointer(&p[0])), uintptr(len(p))
	var old uint32
	if err := windows.VirtualProtect(addr, size, prot, &old); err != nil {
		return err
	}
	if executable {
		if ok, _, err := flushICache.Call(uintptr(windows.CurrentProcess()), addr, size); ok == 0 {
			return err
		}
	}
	return nil
}

func freeCode(p []byte) { windows.VirtualFree(uintptr(unsafe.Pointer(&p[0])), 0, windows.MEM_RELEASE) }
