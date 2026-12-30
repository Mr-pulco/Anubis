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
	procEnumWindows         = user32.NewProc("EnumWindows")
	procIsWindowVisible     = user32.NewProc("IsWindowVisible")
	procGetLastInputInfo    = user32.NewProc("GetLastInputInfo")
	procOpenProcess         = kernel32.NewProc("OpenProcess")
	procQueryFullProcImage  = kernel32.NewProc("QueryFullProcessImageNameW")
	procCloseHandle         = kernel32.NewProc("CloseHandle")
	procGetTickCount64      = kernel32.NewProc("GetTickCount64")
	procGetSystemPowerStat  = kernel32.NewProc("GetSystemPowerStatus")
)

const processQueryLimitedInformation = 0x1000

// ContextSnapshot rassemble des signaux Windows non intrusifs pour varier les interventions.
type ContextSnapshot struct {
	App            string
	Title          string
	BackgroundApps []string
	IdleSeconds    int
	BatteryPct     int
	OnBattery      bool
}

type lastInputInfo struct {
	cbSize uint32
	dwTime uint32
}

type systemPowerStatus struct {
	ACLineStatus        byte
	BatteryFlag         byte
	BatteryLifePercent  byte
	SystemStatusFlag    byte
	BatteryLifeTime     uint32
	BatteryFullLifeTime uint32
}

func getProcNameFromHWND(hwnd uintptr) string {
	var pid uint32
	_, _, _ = procGetWindowThreadPID.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	if pid == 0 {
		return ""
	}
	hProc, _, _ := procOpenProcess.Call(processQueryLimitedInformation, 0, uintptr(pid))
	if hProc == 0 {
		return ""
	}
	defer procCloseHandle.Call(hProc)

	var pathBuf [512]uint16
	size := uint32(len(pathBuf))
	ok, _, _ := procQueryFullProcImage.Call(hProc, 0, uintptr(unsafe.Pointer(&pathBuf[0])), uintptr(unsafe.Pointer(&size)))
	if ok == 0 || size == 0 {
		return ""
	}
	full := string(utf16.Decode(pathBuf[:size]))
	return strings.TrimSuffix(filepath.Base(full), filepath.Ext(full))
}

func getWindowTitle(hwnd uintptr) string {
	var buf [256]uint16
	n, _, _ := procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 {
		return ""
	}
	return string(utf16.Decode(buf[:n]))
}

// ObserveForeground retourne l'application et le titre de la fenêtre active Windows (filtré pour la vie privée).
func ObserveForeground() (app string, title string) {
	hwnd, _, _ := procGetForegroundWindow.Call()
	if hwnd == 0 {
		return "", ""
	}
	title = sanitizeTitle(getWindowTitle(hwnd))
	app = getProcNameFromHWND(hwnd)
	if strings.EqualFold(title, "Anubis Compagnon") {
		return "Bureau", "Bureau Windows"
	}
	return app, title
}

// ObserveContext collecte fenêtre active, autres apps visibles, temps d'inactivité et état batterie.
func ObserveContext() ContextSnapshot {
	app, title := ObserveForeground()
	snap := ContextSnapshot{
		App:        app,
		Title:      title,
		BatteryPct: -1,
	}

	// Temps d'inactivité clavier/souris
	var lii lastInputInfo
	lii.cbSize = uint32(unsafe.Sizeof(lii))
	if ok, _, _ := procGetLastInputInfo.Call(uintptr(unsafe.Pointer(&lii))); ok != 0 {
		ticks, _, _ := procGetTickCount64.Call()
		idleMs := uint32(ticks) - lii.dwTime
		snap.IdleSeconds = int(idleMs / 1000)
	}

	// État batterie / secteur
	var pwr systemPowerStatus
	if ok, _, _ := procGetSystemPowerStat.Call(uintptr(unsafe.Pointer(&pwr))); ok != 0 {
		if pwr.BatteryLifePercent <= 100 {
			snap.BatteryPct = int(pwr.BatteryLifePercent)
		}
		snap.OnBattery = pwr.ACLineStatus == 0
	}

	// Applications visibles en arrière-plan (max 4, sans doublons ni données sensibles)
	seen := map[string]bool{
		strings.ToLower(app): true,
		"explorer":           true,
		"textinputhost":      true,
		"applicationframehost": true,
	}
	var bg []string
	cb := syscall.NewCallback(func(hwnd uintptr, _ uintptr) uintptr {
		if len(bg) >= 4 {
			return 0
		}
		vis, _, _ := procIsWindowVisible.Call(hwnd)
		if vis == 0 {
			return 1
		}
		wt := sanitizeTitle(getWindowTitle(hwnd))
		if wt == "" || wt == "[fenêtre privée]" || strings.EqualFold(wt, "Anubis Compagnon") {
			return 1
		}
		pName := getProcNameFromHWND(hwnd)
		if pName == "" {
			return 1
		}
		low := strings.ToLower(pName)
		if seen[low] {
			return 1
		}
		seen[low] = true
		bg = append(bg, pName)
		return 1
	})
	_, _, _ = procEnumWindows.Call(cb, 0)
	snap.BackgroundApps = bg

	return snap
}
