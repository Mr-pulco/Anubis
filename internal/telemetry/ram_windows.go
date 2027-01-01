//go:build windows

package telemetry

import (
	"syscall"
	"unsafe"
)

type memoryStatusEx struct {
	dwLength                uint32
	dwMemoryLoad            uint32
	ullTotalPhys            uint64
	ullAvailPhys            uint64
	ullTotalPageFile        uint64
	ullAvailPageFile        uint64
	ullTotalVirtual         uint64
	ullAvailVirtual         uint64
	ullAvailExtendedVirtual uint64
}

var (
	k32Mem       = syscall.NewLazyDLL("kernel32.dll")
	procMemStat  = k32Mem.NewProc("GlobalMemoryStatusEx")
)

func probeSystemRAMMB() (usedMB, totalMB float64) {
	var ms memoryStatusEx
	ms.dwLength = uint32(unsafe.Sizeof(ms))
	r, _, _ := procMemStat.Call(uintptr(unsafe.Pointer(&ms)))
	if r == 0 || ms.ullTotalPhys == 0 {
		return 0, 0
	}
	totalMB = float64(ms.ullTotalPhys) / (1024 * 1024)
	usedMB = float64(ms.ullTotalPhys-ms.ullAvailPhys) / (1024 * 1024)
	return usedMB, totalMB
}
