package passeur

import (
	"testing"

	"anubis/internal/balance"
)

func TestCUDADriverDoubleBufferAndPreheat(t *testing.T) {
	tok := balance.NewTokenizer()
	p, err := New(Config{
		DLLPath:      "../../anubis_core.dll",
		UseCUDA:      true,
		VRAMBudgetMB: 1400,
	}, tok)
	if err != nil {
		t.Fatalf("passeur.New: %v", err)
	}
	defer p.Close()

	if !p.UsingNativeDLL() {
		t.Fatalf("anubis_core.dll non chargée")
	}

	experts := []uint32{(0 << 16) | 0, (1 << 16) | 1, (2 << 16) | 2, (3 << 16) | 3}
	promoted, dur, err := p.Preheat(experts, 1400)
	if err != nil {
		t.Fatalf("Preheat: %v", err)
	}
	if promoted != 4 {
		t.Fatalf("attendu 4 experts promus, obtenu %d", promoted)
	}

	st := p.Stats()
	t.Logf("NativeDLL=%v CUDAActive=%d AVX2Active=%d LlamaActive=%d VRAM_Total=%.0fMo VRAM_Free=%.0fMo DMA_ms=%.3f Preheat=%s",
		p.UsingNativeDLL(), st.CUDAActive, st.AVX2Active, st.LlamaActive,
		float64(st.CudaVRAMTotalBytes)/(1024*1024),
		float64(st.CudaVRAMFreeBytes)/(1024*1024),
		st.LastDMABubbleMs, dur)
}
