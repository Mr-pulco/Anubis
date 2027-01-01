//go:build windows

package telemetry

import (
	"os"
	"syscall"
	"unsafe"
)

const enableVirtualTerminalProcessing = 0x0004

func enableConsoleANSI() {
	k32 := syscall.NewLazyDLL("kernel32.dll")
	getMode := k32.NewProc("GetConsoleMode")
	setMode := k32.NewProc("SetConsoleMode")
	for _, f := range []*os.File{os.Stdout, os.Stderr} {
		if f == nil {
			continue
		}
		var mode uint32
		if ok, _, _ := getMode.Call(f.Fd(), uintptr(unsafe.Pointer(&mode))); ok != 0 {
			_, _, _ = setMode.Call(f.Fd(), uintptr(mode|enableVirtualTerminalProcessing))
		}
	}
}
