//go:build windows

package reclaimer

import (
	"encoding/json"
	"os"
	"syscall"
	"time"

	"anubis/internal/engine"
)

const synchronizeAccess = 0x00100000

// WatchdogState persiste les PIDs modifiés sur disque pour le watchdog hors-processus (Section 13.5).
type WatchdogState struct {
	PIDs            []uint32 `json:"pids"`
	EnableEcoQoS    bool     `json:"enable_eco_qos"`
	CapWorkingSetMB uint64   `json:"cap_working_set_mb"`
}

func (r *Reclaimer) SaveStateFile(path string) error {
	r.mu.Lock()
	st := WatchdogState{
		PIDs:            append([]uint32(nil), r.modifiedPIDs...),
		EnableEcoQoS:    r.cfg.EnableEcoQoS,
		CapWorkingSetMB: r.cfg.CapWorkingSetMB,
	}
	r.mu.Unlock()
	b, err := json.Marshal(st)
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o644)
}

// RunWatchdog bloque sur le handle du processus parent (0% CPU) et restaure
// immédiatement tous les quotas OS / EcoQoS si le parent s'arrête ou crashe.
func RunWatchdog(parentPID uint32, stateFile string) error {
	hParent, err := syscall.OpenProcess(synchronizeAccess, false, parentPID)
	if err == nil {
		_, _ = syscall.WaitForSingleObject(hParent, syscall.INFINITE)
		_ = syscall.CloseHandle(hParent)
	} else {
		// Fallback polling si le parent a déjà disparu
		time.Sleep(200 * time.Millisecond)
	}

	b, err := os.ReadFile(stateFile)
	if err != nil {
		return nil
	}
	var st WatchdogState
	if err := json.Unmarshal(b, &st); err != nil {
		return err
	}
	rec := New(engine.MemoryReclaimerConfig{
		EnableEcoQoS:    st.EnableEcoQoS,
		CapWorkingSetMB: st.CapWorkingSetMB,
	})
	rec.modifiedPIDs = st.PIDs
	rec.Restore()
	_ = os.Remove(stateFile)
	return nil
}
