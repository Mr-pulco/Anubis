package telemetry

import (
	"context"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"anubis/internal/engine"
)

// Collector centralise les métriques /metrics, le flux SSE /v1/telemetry/stream
// et la boucle de gouvernance thermique (Section 10 & 13.1-13.2).
type Collector struct {
	mu       sync.RWMutex
	snapshot engine.TelemetrySnapshot
	active   bool

	gpuLimitC int
	cpuLimitC int
}

func NewCollector() *Collector {
	return &Collector{
		gpuLimitC: 85,
		cpuLimitC: 92,
		snapshot: engine.TelemetrySnapshot{
			Timestamp:       time.Now(),
			ActivePreset:    "code_go",
			PowerProfile:    "balanced",
			ReclaimerStatus: "idle",
		},
	}
}

func (c *Collector) SetThermalLimits(gpuC, cpuC int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if gpuC > 0 {
		c.gpuLimitC = gpuC
	}
	if cpuC > 0 {
		c.cpuLimitC = cpuC
	}
}

func (c *Collector) SetActive(active bool) {
	c.mu.Lock()
	c.active = active
	c.mu.Unlock()
}

func (c *Collector) IsActive() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.active
}

func (c *Collector) Update(fn func(s *engine.TelemetrySnapshot)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	fn(&c.snapshot)
	c.snapshot.Timestamp = time.Now()
	c.snapshot.ThermalThrottled = c.snapshot.GPUTempC >= float64(c.gpuLimitC) || c.snapshot.CPUTempC >= float64(c.cpuLimitC)
}

func (c *Collector) Snapshot() engine.TelemetrySnapshot {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.snapshot
}

// StartThermalLoop sonde périodiquement la température et la VRAM réelle GPU (nvidia-smi).
func (c *Collector) StartThermalLoop(ctx context.Context) {
	updateOnce := func() {
		gpuTemp, vramUsed, vramTotal := probeNvidiaGPU()
		c.Update(func(s *engine.TelemetrySnapshot) {
			if gpuTemp > 0 {
				s.GPUTempC = gpuTemp
			}
			if vramTotal > 0 {
				s.VRAMUsedMB = vramUsed
				s.VRAMTotalMB = vramTotal
			}
		})
	}
	updateOnce()
	ticker := time.NewTicker(2 * time.Second)
	go func() {
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				updateOnce()
			}
		}
	}()
}

func probeNvidiaGPU() (tempC, memUsedMB, memTotalMB float64) {
	ctx, cancel := context.WithTimeout(context.Background(), 600*time.Millisecond)
	defer cancel()
	cmd := exec.CommandContext(ctx, "nvidia-smi",
		"--query-gpu=temperature.gpu,memory.used,memory.total",
		"--format=csv,noheader,nounits")
	out, err := cmd.Output()
	if err != nil {
		return 0, 0, 0
	}
	line := strings.TrimSpace(strings.Split(string(out), "\n")[0])
	parts := strings.Split(line, ",")
	if len(parts) >= 1 {
		tempC, _ = strconv.ParseFloat(strings.TrimSpace(parts[0]), 64)
	}
	if len(parts) >= 3 {
		memUsedMB, _ = strconv.ParseFloat(strings.TrimSpace(parts[1]), 64)
		memTotalMB, _ = strconv.ParseFloat(strings.TrimSpace(parts[2]), 64)
	}
	return tempC, memUsedMB, memTotalMB
}

// PrometheusFormat exporte toutes les métriques de la Section 10 au format Prometheus.
func (c *Collector) PrometheusFormat() string {
	s := c.Snapshot()
	var b strings.Builder
	fmt.Fprintf(&b, "# TYPE compact_duration_ms gauge\ncompact_duration_ms %.3f\n", s.CompactDurationMs)
	fmt.Fprintf(&b, "# TYPE preset_switch_ms gauge\npreset_switch_ms %.3f\n", s.PresetSwitchMs)
	fmt.Fprintf(&b, "# TYPE preheat_cycle_ms gauge\npreheat_cycle_ms %.3f\n", s.PreheatCycleMs)
	fmt.Fprintf(&b, "# TYPE ram_reclaimed_mb gauge\nram_reclaimed_mb %.2f\n", s.RAMReclaimedMB)
	fmt.Fprintf(&b, "# TYPE dma_bubble_ms gauge\ndma_bubble_ms %.3f\n", s.DMABubbleMs)
	fmt.Fprintf(&b, "# TYPE decode_tok_per_s gauge\ndecode_tok_per_s %.2f\n", s.DecodeTokPerS)
	fmt.Fprintf(&b, "# TYPE ttft_ms gauge\nttft_ms %.3f\n", s.TTFTMs)
	fmt.Fprintf(&b, "# TYPE hot_expert_hit_ratio gauge\nhot_expert_hit_ratio %.4f\n", s.HotExpertHitRatio)
	fmt.Fprintf(&b, "# TYPE speculative_accept_rate gauge\nspeculative_accept_rate %.4f\n", s.SpeculativeAcceptRate)
	fmt.Fprintf(&b, "# TYPE markov_prefetch_hit_ratio gauge\nmarkov_prefetch_hit_ratio %.4f\n", s.MarkovPrefetchHitRatio)
	fmt.Fprintf(&b, "# TYPE cow_fork_count counter\ncow_fork_count %d\n", s.CoWForkCount)
	fmt.Fprintf(&b, "# TYPE vram_used_mb gauge\nvram_used_mb %.2f\n", s.VRAMUsedMB)
	fmt.Fprintf(&b, "# TYPE pinned_ram_mb gauge\npinned_ram_mb %.2f\n", s.PinnedRAMMB)
	fmt.Fprintf(&b, "# TYPE cpu_temp_c gauge\ncpu_temp_c %.1f\n", s.CPUTempC)
	fmt.Fprintf(&b, "# TYPE gpu_temp_c gauge\ngpu_temp_c %.1f\n", s.GPUTempC)
	return b.String()
}
