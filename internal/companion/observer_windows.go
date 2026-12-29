//go:build windows

package companion

import (
	"path/filepath"
	"strings"
	"syscall"
	"unicode/utf16"
	"unsafe"
)

var (
	user32                  = syscall.NewLazyDLL("user32.dll")
	kernel32                = syscall.NewLazyDLL("kernel32.dll")
	procGetForegroundWindow = user32.NewProc("GetForegroundWindow")
	procGetWindowTextW      = user32.NewProc("GetWindowTextW")
	procGetWindowThreadPID  = user32.NewProc("GetWindowThreadProcessId")
	procOpenProcess         = kernel32.NewProc("OpenProcess")
	procQueryFullProcImage  = kernel32.NewProc("QueryFullProcessImageNameW")
	procCloseHandle         = kernel32.NewProc("CloseHandle")
)

const processQueryLimitedInformation = 0x1000

// ObserveForeground retourne l'application et le titre de la fenêtre active Windows (filtré pour la vie privée).
func ObserveForeground() (app string, title string) {
	hwnd, _, _ := procGetForegroundWindow.Call()
	if hwnd == 0 {
		return "", ""
	}

	var buf [256]uint16
	n, _, _ := procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n > 0 {
		title = string(utf16.Decode(buf[:n]))
	}

	var pid uint32
	_, _, _ = procGetWindowThreadPID.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	if pid != 0 {
		hProc, _, _ := procOpenProcess.Call(processQueryLimitedInformation, 0, uintptr(pid))
		if hProc != 0 {
			var pathBuf [512]uint16
			size := uint32(len(pathBuf))
			ok, _, _ := procQueryFullProcImage.Call(hProc, 0, uintptr(unsafe.Pointer(&pathBuf[0])), uintptr(unsafe.Pointer(&size)))
			_, _, _ = procCloseHandle.Call(hProc)
			if ok != 0 && size > 0 {
				full := string(utf16.Decode(pathBuf[:size]))
				app = strings.TrimSuffix(filepath.Base(full), filepath.Ext(full))
			}
		}
	}

	title = sanitizeTitle(title)
	if strings.EqualFold(title, "Anubis Compagnon") {
		return "Bureau", "Bureau Windows"
	}
	return app, title
}
