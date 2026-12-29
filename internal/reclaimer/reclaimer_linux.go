//go:build linux

package reclaimer

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"anubis/internal/engine"
)

type ReclaimReport struct {
	BeforeAvailMB    float64       `json:"before_avail_mb"`
	AfterAvailMB     float64       `json:"after_avail_mb"`
	ReclaimedMB      float64       `json:"reclaimed_mb"`
	TrimmedProcesses int           `json:"trimmed_processes"`
	EcoQoSApplied    int           `json:"eco_qos_applied"`
	Duration         time.Duration `json:"duration"`
	Status           string        `json:"status"`
}

type Reclaimer struct {
	mu            sync.Mutex
	cfg           engine.MemoryReclaimerConfig
	lockedRegions [][]byte
	lastReport    ReclaimReport
}

func DefaultConfig() engine.MemoryReclaimerConfig {
	return engine.MemoryReclaimerConfig{
		Enabled:         true,
		LockModelMemory: true,
	}
}

func New(cfg engine.MemoryReclaimerConfig) *Reclaimer {
	return &Reclaimer{cfg: cfg, lastReport: ReclaimReport{Status: "idle"}}
}

// Reclaim déclenche memory.reclaim sur le cgroup v2 courant (Section 11 Linux).
func (r *Reclaimer) Reclaim() ReclaimReport {
	r.mu.Lock()
	defer r.mu.Unlock()
	t0 := time.Now()
	cgRel := "/"
	if data, err := os.ReadFile("/proc/self/cgroup"); err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			if strings.HasPrefix(line, "0::") {
				cgRel = strings.TrimSpace(strings.TrimPrefix(line, "0::"))
				break
			}
		}
	}
	reclaimPath := filepath.Join("/sys/fs/cgroup", cgRel, "memory.reclaim")
	target := "2G"
	if r.cfg.TargetFreeRAMMB > 0 {
		target = fmt.Sprintf("%dM", r.cfg.TargetFreeRAMMB)
	}
	status := "cgroup_v2_reclaim_skipped"
	if err := os.WriteFile(reclaimPath, []byte(target), 0o644); err == nil {
		status = "cgroup_v2_reclaimed (" + target + ")"
	}
	r.lastReport = ReclaimReport{Duration: time.Since(t0), Status: status}
	return r.lastReport
}

func (r *Reclaimer) LockSlice(buf []byte) error {
	if len(buf) == 0 {
		return nil
	}
	_, _, errno := syscall.Syscall(syscall.SYS_MLOCK, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), 0)
	if errno != 0 {
		return errno
	}
	r.mu.Lock()
	r.lockedRegions = append(r.lockedRegions, buf)
	r.mu.Unlock()
	return nil
}

func (r *Reclaimer) Restore() {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, buf := range r.lockedRegions {
		if len(buf) > 0 {
			_, _, _ = syscall.Syscall(syscall.SYS_MUNLOCK, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), 0)
		}
	}
	r.lockedRegions = nil
	r.lastReport.Status = "restored"
}

func (r *Reclaimer) LastReport() ReclaimReport {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.lastReport
}
