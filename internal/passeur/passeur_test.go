package passeur

import (
	"os"
	"path/filepath"
	"testing"

	"anubis/internal/balance"
	"sillage"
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
	t.Logf("NativeDLL=%v CUDAActive=%d AVX2Active=1 LlamaActive=%d VRAM_Total=%.0fMo VRAM_Free=%.0fMo DMA_ms=%.3f Preheat=%s",
		p.UsingNativeDLL(), st.CUDAActive, st.LlamaActive,
		float64(st.CudaVRAMTotalBytes)/(1024*1024),
		float64(st.CudaVRAMFreeBytes)/(1024*1024),
		st.LastDMABubbleMs, dur)
}

func TestThermalGovernanceHysteresis(t *testing.T) {
	tok := balance.NewTokenizer()
	p, err := New(Config{CPUThreads: 7}, tok)
	if err != nil {
		t.Fatalf("passeur.New: %v", err)
	}
	defer p.Close()

	if p.EnforceThermalPolicy(70, 75) {
		t.Fatalf("ne devrait pas throttler à 70/75°C")
	}
	if !p.EnforceThermalPolicy(85, 80) {
		t.Fatalf("devrait throttler à GPU 85°C")
	}
	if !p.EnforceThermalPolicy(81, 82) {
		t.Fatalf("hystérésis : devrait rester throttlé à 81°C")
	}
	if p.EnforceThermalPolicy(78, 80) {
		t.Fatalf("devrait restaurer à 78/80°C")
	}
}

func TestSillageIntegration(t *testing.T) {
	tok := balance.NewTokenizer()
	p, err := New(Config{CPUThreads: 7}, tok)
	if err != nil {
		t.Fatalf("passeur.New: %v", err)
	}
	defer p.Close()

	arena := sillage.NewArena()
	buf, _ := sillage.AlignedBuffer(128)
	buf[0] = 0xAB
	if st := arena.RegisterExpert(3, 12, 0xFF, buf, sillage.ModeSparse); st != sillage.StatusOK {
		t.Fatalf("RegisterExpert: %d", st)
	}
	p.AttachSillage(arena, arena)
	span, mask, ok := p.ResolveExpertSpan(3, 12)
	if !ok || mask != 0xFF || span.AsBytes()[0] != 0xAB {
		t.Fatalf("ResolveExpertSpan échoué: ok=%v mask=%x", ok, mask)
	}
	p.ReleaseExpertSpan(3, 12)
}

func TestSillageBakeRoundtrip(t *testing.T) {
	dir := t.TempDir()
	srcPath := filepath.Join(dir, "kv.llama")
	dstPath := filepath.Join(dir, "kv_restored.llama")
	orig := make([]byte, 4096)
	orig[0] = 0x11
	orig[1024] = 0x22
	orig[4095] = 0x33
	if err := os.WriteFile(srcPath, orig, 0o600); err != nil {
		t.Fatal(err)
	}
	rawB, bakedB, err := BakeFileWithSillage(srcPath)
	if err != nil || rawB != 4096 || bakedB <= 0 || bakedB >= rawB {
		t.Fatalf("BakeFileWithSillage inattendu: raw=%d baked=%d err=%v", rawB, bakedB, err)
	}
	if err := UnbakeFileWithSillage(srcPath+".sillage", dstPath); err != nil {
		t.Fatalf("UnbakeFileWithSillage: %v", err)
	}
	got, err := os.ReadFile(dstPath)
	if err != nil || len(got) != len(orig) {
		t.Fatalf("lecture restaurée échouée: len=%d err=%v", len(got), err)
	}
	for i := range orig {
		if got[i] != orig[i] {
			t.Fatalf("mismatch octet %d: got=%x want=%x", i, got[i], orig[i])
		}
	}
}

func TestIQuantsAndDequant(t *testing.T) {
	types := []uint32{
		GGMLTypeIQ2XXS, GGMLTypeIQ2XS, GGMLTypeIQ3XXS,
		GGMLTypeIQ1S, GGMLTypeIQ4NL, GGMLTypeIQ3S,
		GGMLTypeIQ2S, GGMLTypeIQ4XS, GGMLTypeIQ1M,
	}
	for _, tp := range types {
		if !IsIQuant(tp) {
			t.Fatalf("type %d devrait être reconnu comme I-Quant", tp)
		}
		bytes, ok := IQuantTensorBytes(tp, 256)
		if !ok || bytes == 0 {
			t.Fatalf("IQuantTensorBytes(%d) invalide: %d %v", tp, bytes, ok)
		}
	}

	// Test IQ4_NL (d = 1.0 -> fp16 0x3C00)
	blk := make([]byte, 18)
	blk[0] = 0x00
	blk[1] = 0x3C
	blk[2] = 0x80 // low nibble 0 (-127), high nibble 8 (+1)
	dst := make([]float32, 32)
	DequantIQ4NL(blk, dst, 1)
	if dst[0] != -127.0 || dst[16] != 1.0 {
		t.Fatalf("DequantIQ4NL inattendu: dst[0]=%v dst[16]=%v", dst[0], dst[16])
	}
}

func TestHotExpertCacheAndDirectIO(t *testing.T) {
	c := NewHotExpertCache(2, 512*1024*1024)
	if c.Touch(0, 1, 4096, 1024*1024*1024) {
		t.Fatal("premier accès devrait être un miss")
	}
	if !c.Touch(0, 1, 4096, 1024*1024*1024) {
		t.Fatal("deuxième accès devrait être un hit")
	}
	// Vérifie la protection anti-spill WDDM si VRAM libre < 512 Mo
	if c.Touch(0, 2, 4096, 128*1024*1024) {
		t.Fatal("allocation refusée attendue sous seuil VRAM")
	}
	_, _, _, res := c.Stats()
	if res != 1 {
		t.Fatalf("attendu 1 expert résident, obtenu %d", res)
	}

	// Test DirectNVMeReader sur un fichier aligné 4096o
	dir := t.TempDir()
	p := filepath.Join(dir, "nvme_test.bin")
	payload := make([]byte, 8192)
	for i := range payload {
		payload[i] = byte(i & 0xFF)
	}
	if err := os.WriteFile(p, payload, 0o600); err != nil {
		t.Fatal(err)
	}
	r, err := OpenDirectNVMe(p, 4096)
	if err != nil {
		t.Fatalf("OpenDirectNVMe: %v", err)
	}
	defer r.Close()
	out := make([]byte, 100)
	n, err := r.ReadAtAligned(out, 123)
	if err != nil || n != 100 {
		t.Fatalf("ReadAtAligned: n=%d err=%v", n, err)
	}
	for i := range out {
		if out[i] != payload[123+i] {
			t.Fatalf("DirectNVMe mismatch à %d: got=%d want=%d", i, out[i], payload[123+i])
		}
	}
}
