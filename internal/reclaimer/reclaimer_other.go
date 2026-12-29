//go:build !windows && !linux

package reclaimer

import (
	"time"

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
	cfg        engine.MemoryReclaimerConfig
	lastReport ReclaimReport
}

func DefaultConfig() engine.MemoryReclaimerConfig {
	return engine.MemoryReclaimerConfig{Enabled: false}
}

func New(cfg engine.MemoryReclaimerConfig) *Reclaimer {
	return &Reclaimer{cfg: cfg, lastReport: ReclaimReport{Status: "noop_non_windows"}}
}

func (r *Reclaimer) Reclaim() ReclaimReport {
	r.lastReport.Status = "cgroup_v2_noop"
	return r.lastReport
}

func (r *Reclaimer) LockSlice(buf []byte) error { return nil }
func (r *Reclaimer) Restore()                   { r.lastReport.Status = "restored" }
func (r *Reclaimer) LastReport() ReclaimReport  { return r.lastReport }
