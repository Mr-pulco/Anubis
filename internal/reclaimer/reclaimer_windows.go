//go:build windows

package reclaimer

import (
	"fmt"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"anubis/internal/engine"
)

var (
	modKernel32 = syscall.NewLazyDLL("kernel32.dll")
	modPsapi    = syscall.NewLazyDLL("psapi.dll")

	procCreateToolhelp32Snapshot   = modKernel32.NewProc("CreateToolhelp32Snapshot")
	procProcess32FirstW            = modKernel32.NewProc("Process32FirstW")
	procProcess32NextW             = modKernel32.NewProc("Process32NextW")
	procOpenProcess                = modKernel32.NewProc("OpenProcess")
	procCloseHandle                = modKernel32.NewProc("CloseHandle")
	procSetProcessWorkingSetSizeEx = modKernel32.NewProc("SetProcessWorkingSetSizeEx")
	procSetProcessInformation      = modKernel32.NewProc("SetProcessInformation")
	procVirtualLock                = modKernel32.NewProc("VirtualLock")
	procVirtualUnlock              = modKernel32.NewProc("VirtualUnlock")
	procGlobalMemoryStatusEx       = modKernel32.NewProc("GlobalMemoryStatusEx")
	procEmptyWorkingSet            = modPsapi.NewProc("EmptyWorkingSet")
)

const (
	th32csSnapProcess              = 0x00000002
	processSetQuota                = 0x0100
	processQueryLimitedInformation = 0x1000
	processSetInformation          = 0x0200
	processPowerThrottling         = 4
	powerThrottlingCurrentVersion  = 1
	powerThrottlingEcoQoS          = 0x1
	quotaLimitsHardWSMaxEnable     = 0x00000004
	quotaLimitsHardWSMaxDisable    = 0x00000008
)

type processEntry32 struct {
	Size            uint32
	Usage           uint32
	ProcessID       uint32
	DefaultHeapID   uintptr
	ModuleID        uint32
	Threads         uint32
	ParentProcessID uint32
	PriClassBase    int32
	Flags           uint32
	ExeFile         [260]uint16
}

type memoryStatusEx struct {
	Length               uint32
	MemoryLoad           uint32
	TotalPhys            uint64
	AvailPhys            uint64
	TotalPageFile        uint64
	AvailPageFile        uint64
	TotalVirtual         uint64
	AvailVirtual         uint64
	AvailExtendedVirtual uint64
}

type processPowerThrottlingState struct {
	Version     uint32
	ControlMask uint32
	StateMask   uint32
}

// ReclaimReport synthétise une passe de libération RAM (Section 11).
type ReclaimReport struct {
	BeforeAvailMB    float64       `json:"before_avail_mb"`
	AfterAvailMB     float64       `json:"after_avail_mb"`
	ReclaimedMB      float64       `json:"reclaimed_mb"`
	TrimmedProcesses int           `json:"trimmed_processes"`
	EcoQoSApplied    int           `json:"eco_qos_applied"`
	Duration         time.Duration `json:"duration"`
	Status           string        `json:"status"`
}

// Reclaimer gère la purge Working Set, EcoQoS et VirtualLock sous Windows 11,
// et conserve les PIDs modifiés pour restauration complète à l'arrêt (Section 13.5).
type Reclaimer struct {
	mu           sync.Mutex
	cfg          engine.MemoryReclaimerConfig
	modifiedPIDs []uint32
	lockedRegions []lockedMem
	lastReport   ReclaimReport
}

type lockedMem struct {
	addr uintptr
	size uintptr
}

func DefaultConfig() engine.MemoryReclaimerConfig {
	return engine.MemoryReclaimerConfig{
		Enabled:         true,
		TargetFreeRAMMB: 16384,
		LockModelMemory: true,
		EnableEcoQoS:    true,
		CapWorkingSetMB: 0,
		ProtectedProcesses: []string{
			"system", "registry", "smss.exe", "csrss.exe", "wininit.exe",
			"services.exe", "lsass.exe", "dwm.exe", "explorer.exe", "anubis.exe",
		},
		TargetProcesses: []string{
			"chrome.exe", "msedge.exe", "firefox.exe", "code.exe",
			"discord.exe", "spotify.exe", "teams.exe", "slack.exe", "electron.exe",
		},
	}
}

func New(cfg engine.MemoryReclaimerConfig) *Reclaimer {
	return &Reclaimer{
		cfg: cfg,
		lastReport: ReclaimReport{
			Status: "idle",
		},
	}
}

func queryAvailRAMMB() float64 {
	var ms memoryStatusEx
	ms.Length = uint32(unsafe.Sizeof(ms))
	r, _, _ := procGlobalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&ms)))
	if r == 0 {
		return 0
	}
	return float64(ms.AvailPhys) / (1024.0 * 1024.0)
}

// Reclaim exécute la purge Working Set et l'activation EcoQoS sur les applications non essentielles.
func (r *Reclaimer) Reclaim() ReclaimReport {
	r.mu.Lock()
	defer r.mu.Unlock()

	t0 := time.Now()
	before := queryAvailRAMMB()

	snap, _, _ := procCreateToolhelp32Snapshot.Call(th32csSnapProcess, 0)
	if snap == 0 || snap == ^uintptr(0) {
		r.lastReport = ReclaimReport{
			BeforeAvailMB: before,
			AfterAvailMB:  before,
			Duration:      time.Since(t0),
			Status:        "snapshot_error",
		}
		return r.lastReport
	}
	defer procCloseHandle.Call(snap)

	protected := make(map[string]bool, len(r.cfg.ProtectedProcesses))
	for _, p := range r.cfg.ProtectedProcesses {
		protected[strings.ToLower(p)] = true
	}
	targets := make(map[string]bool, len(r.cfg.TargetProcesses))
	for _, p := range r.cfg.TargetProcesses {
		targets[strings.ToLower(p)] = true
	}

	selfPID := uint32(syscall.Getpid())
	var entry processEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))

	trimmed := 0
	ecoCount := 0

	ret, _, _ := procProcess32FirstW.Call(snap, uintptr(unsafe.Pointer(&entry)))
	for ret != 0 {
		pid := entry.ProcessID
		exe := strings.ToLower(syscall.UTF16ToString(entry.ExeFile[:]))

		shouldTarget := pid != 0 && pid != selfPID && !protected[exe] && (len(targets) == 0 || targets[exe])
		if shouldTarget {
			access := uintptr(processSetQuota | processQueryLimitedInformation | processSetInformation)
			hProc, _, _ := procOpenProcess.Call(access, 0, uintptr(pid))
			if hProc != 0 {
				// 1. Purge Working Set -> OS Memory Compression avant débordement NVMe
				ok, _, _ := procEmptyWorkingSet.Call(hProc)
				if ok != 0 {
					trimmed++
				}

				// 2. Plafonnement temporaire optionnel du Working Set
				if r.cfg.CapWorkingSetMB > 0 {
					maxBytes := uintptr(r.cfg.CapWorkingSetMB) * 1024 * 1024
					minBytes := uintptr(4 * 1024 * 1024)
					procSetProcessWorkingSetSizeEx.Call(hProc, minBytes, maxBytes, quotaLimitsHardWSMaxEnable)
				}

				// 3. Efficiency Mode / EcoQoS dynamique
				if r.cfg.EnableEcoQoS {
					pts := processPowerThrottlingState{
						Version:     powerThrottlingCurrentVersion,
						ControlMask: powerThrottlingEcoQoS,
						StateMask:   powerThrottlingEcoQoS,
					}
					okEco, _, _ := procSetProcessInformation.Call(
						hProc,
						processPowerThrottling,
						uintptr(unsafe.Pointer(&pts)),
						uintptr(unsafe.Sizeof(pts)),
					)
					if okEco != 0 {
						ecoCount++
					}
				}

				r.modifiedPIDs = append(r.modifiedPIDs, pid)
				procCloseHandle.Call(hProc)
			}
		}

		ret, _, _ = procProcess32NextW.Call(snap, uintptr(unsafe.Pointer(&entry)))
	}

	after := queryAvailRAMMB()
	reclaimed := after - before
	if reclaimed < 0 {
		reclaimed = 0
	}

	r.lastReport = ReclaimReport{
		BeforeAvailMB:    before,
		AfterAvailMB:     after,
		ReclaimedMB:      reclaimed,
		TrimmedProcesses: trimmed,
		EcoQoSApplied:    ecoCount,
		Duration:         time.Since(t0),
		Status:           fmt.Sprintf("reclaimed (%d procs, %d ecoqos)", trimmed, ecoCount),
	}
	return r.lastReport
}

// LockSlice verrouille une tranche mémoire en RAM physique via VirtualLock (Section 11).
func (r *Reclaimer) LockSlice(buf []byte) error {
	if len(buf) == 0 {
		return nil
	}
	addr := uintptr(unsafe.Pointer(&buf[0]))
	size := uintptr(len(buf))
	ok, _, err := procVirtualLock.Call(addr, size)
	if ok == 0 {
		return fmt.Errorf("VirtualLock: %w", err)
	}
	r.mu.Lock()
	r.lockedRegions = append(r.lockedRegions, lockedMem{addr: addr, size: size})
	r.mu.Unlock()
	return nil
}

// Restore lève les verrous VirtualLock, désactive EcoQoS et restaure les quotas Working Set (Section 13.5).
func (r *Reclaimer) Restore() {
	r.mu.Lock()
	defer r.mu.Unlock()

	for _, reg := range r.lockedRegions {
		procVirtualUnlock.Call(reg.addr, reg.size)
	}
	r.lockedRegions = nil

	for _, pid := range r.modifiedPIDs {
		access := uintptr(processSetQuota | processSetInformation)
		hProc, _, _ := procOpenProcess.Call(access, 0, uintptr(pid))
		if hProc == 0 {
			continue
		}
		if r.cfg.CapWorkingSetMB > 0 {
			procSetProcessWorkingSetSizeEx.Call(hProc, ^uintptr(0), ^uintptr(0), quotaLimitsHardWSMaxDisable)
		}
		if r.cfg.EnableEcoQoS {
			pts := processPowerThrottlingState{
				Version:     powerThrottlingCurrentVersion,
				ControlMask: powerThrottlingEcoQoS,
				StateMask:   0, // Désactivation EcoQoS
			}
			procSetProcessInformation.Call(
				hProc,
				processPowerThrottling,
				uintptr(unsafe.Pointer(&pts)),
				uintptr(unsafe.Sizeof(pts)),
			)
		}
		procCloseHandle.Call(hProc)
	}
	r.modifiedPIDs = nil
	r.lastReport.Status = "restored"
}

func (r *Reclaimer) LastReport() ReclaimReport {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.lastReport
}
