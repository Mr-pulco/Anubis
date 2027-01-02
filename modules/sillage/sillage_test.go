package sillage

import (
	"os"
	"path/filepath"
	"testing"
	"unsafe"
)

func TestSparseEncodeGetDecodeZone(t *testing.T) {
	src := make([]uint32, 200)
	src[3] = 42
	src[63] = 99
	src[64] = 7
	src[130] = 123456
	src[199] = 888

	sa := Encode(src)
	if len(sa.Values) != 5 {
		t.Fatalf("attendu 5 valeurs non nulles, obtenu %d", len(sa.Values))
	}
	for i, want := range src {
		if got := sa.Get(i); got != want {
			t.Fatalf("Get(%d) = %d, attendu %d", i, got, want)
		}
	}

	var zone [64]uint32
	for z := 0; z < len(sa.Masks); z++ {
		sa.DecodeZone(z, &zone)
		base := z * 64
		for i := 0; i < 64 && base+i < len(src); i++ {
			if zone[i] != src[base+i] {
				t.Fatalf("DecodeZone(%d)[%d] = %d, attendu %d", z, i, zone[i], src[base+i])
			}
		}
	}
}

func TestPolyArrayAllModes(t *testing.T) {
	src := make([]uint32, 256)
	// Zone 0 (0..63): Empty
	// Zone 1 (64..127): Run (constante 77)
	for i := 64; i < 128; i++ {
		src[i] = 77
	}
	// Zone 2 (128..191): Raw (60 valeurs non nulles >= 48)
	for i := 128; i < 188; i++ {
		src[i] = uint32(i + 1)
	}
	// Zone 3 (192..255): Sparse (3 valeurs)
	src[195] = 11
	src[220] = 22
	src[255] = 33

	pa := EncodePoly(src)
	if pa.zoneTag(0) != ModeEmpty || pa.zoneTag(1) != ModeRun || pa.zoneTag(2) != ModeRaw || pa.zoneTag(3) != ModeSparse {
		t.Fatalf("tags inattendus: %d, %d, %d, %d", pa.zoneTag(0), pa.zoneTag(1), pa.zoneTag(2), pa.zoneTag(3))
	}
	for i, want := range src {
		if got := pa.Get(i); got != want {
			t.Fatalf("Poly.Get(%d) = %d, attendu %d", i, got, want)
		}
	}

	var dst [64]uint32
	for z := 0; z < 4; z++ {
		pa.DecodeZone(z, &dst)
		for i := 0; i < 64; i++ {
			if dst[i] != src[z*64+i] {
				t.Fatalf("Poly.DecodeZone(%d)[%d] = %d, attendu %d", z, i, dst[i], src[z*64+i])
			}
		}
	}
}

func TestXorDeltaAndBitSlicing(t *testing.T) {
	src := []uint32{0x12340001, 0x12340002, 0x12340003, 0x12340004}
	delta := make([]uint32, len(src))
	dec := make([]uint32, len(src))
	XorDeltaEncode(src, delta)
	XorDeltaDecode(delta, dec)
	for i := range src {
		if dec[i] != src[i] {
			t.Fatalf("XorDelta[%d] = %x, attendu %x", i, dec[i], src[i])
		}
	}

	msb := make([]uint16, 4)
	lsb := make([]uint16, 4)
	out := make([]uint32, 4)
	SplitMSB16LSB16(src, msb, lsb)
	ReconstructMSB16LSB16(msb, lsb, 0b1010, out)
	if out[0] != 0x12340000 || out[1] != src[1] || out[2] != 0x12340000 || out[3] != src[3] {
		t.Fatalf("ReconstructMSB16LSB16 inattendu: %#v", out)
	}
}

func TestArenaZeroCopyKVAndMoE(t *testing.T) {
	msb, msbPtr := AlignedBuffer(256)
	lsb, _ := AlignedBuffer(256)
	dst, _ := AlignedBuffer(256)
	if uintptr(msbPtr)&63 != 0 {
		t.Fatal("AlignedBuffer non aligné sur 64 octets")
	}
	msb[0] = 0xAA
	lsb[4] = 0x55

	arena := NewArena()
	var kvRefiner KVRefiner = arena
	var moeStore MoEStore = arena

	if st := arena.RegisterKVBlock(1, 0, msb, lsb, ModeRaw); st != StatusOK {
		t.Fatalf("RegisterKVBlock = %d", st)
	}
	span, st := kvRefiner.AcquireMSB(1, 0)
	if st != StatusOK || span.AsBytes()[0] != 0xAA {
		t.Fatalf("AcquireMSB échoué: st=%d", st)
	}
	if st := kvRefiner.RefineLSB(1, 0, 1<<1, dst); st != StatusOK || dst[4] != 0x55 {
		t.Fatalf("RefineLSB échoué: st=%d dst[4]=%x", st, dst[4])
	}

	expBuf, _ := AlignedBuffer(128)
	expBuf[0] = 0x7F
	if st := arena.RegisterExpert(2, 5, 0xF, expBuf, ModeSparse); st != StatusOK {
		t.Fatalf("RegisterExpert = %d", st)
	}
	ev, mask, st := moeStore.GetExpertView(2, 5)
	if st != StatusOK || mask != 0xF || ev.AsBytes()[0] != 0x7F {
		t.Fatalf("GetExpertView échoué: st=%d mask=%x", st, mask)
	}
	// Tant que non relâché, réécrire l'expert doit être bloqué.
	if st := arena.RegisterExpert(2, 5, 0x1, expBuf, ModeSparse); st != StatusErrInvalid {
		t.Fatalf("expected StatusErrInvalid while pinned, got %d", st)
	}
	moeStore.ReleaseExpert(2, 5)
	if st := arena.RegisterExpert(2, 5, 0x1, expBuf, ModeSparse); st != StatusOK {
		t.Fatalf("RegisterExpert après Release = %d", st)
	}
	_ = unsafe.Sizeof(SpanView{})
}

func makeBenchData(n int, zeroPct int) []uint32 {
	out := make([]uint32, n)
	for i := range out {
		if (i*37)%100 >= zeroPct {
			out[i] = uint32(i + 1)
		}
	}
	return out
}

func BenchmarkDecodeZoneSparse80PctZeros(b *testing.B) {
	sa := Encode(makeBenchData(1<<16, 80))
	var dst [64]uint32
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		sa.DecodeZone(i%len(sa.Masks), &dst)
	}
}

func BenchmarkDecodeZonePoly80PctZeros(b *testing.B) {
	pa := EncodePoly(makeBenchData(1<<16, 80))
	var dst [64]uint32
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		pa.DecodeZone(i%len(pa.Offsets), &dst)
	}
}

func TestChunkedPolyAndDeltaCompact(t *testing.T) {
	src := makeBenchData(20000, 75)
	ca := EncodeChunked(src, 4096)
	if len(ca.Chunks) != 5 {
		t.Fatalf("attendu 5 chunks, obtenu %d", len(ca.Chunks))
	}
	ca.Set(10, 99999)
	ca.Set(15000, 55555)
	if ca.PendingDeltas() != 2 || ca.Get(10) != 99999 || ca.Get(15000) != 55555 {
		t.Fatalf("delta non pris en compte: pending=%d get10=%d", ca.PendingDeltas(), ca.Get(10))
	}
	ca.Compact()
	if ca.PendingDeltas() != 0 || ca.Get(10) != 99999 || ca.Get(15000) != 55555 {
		t.Fatalf("Compact échoué: pending=%d get10=%d", ca.PendingDeltas(), ca.Get(10))
	}
}

func TestBakedWriteAndMmapOpen(t *testing.T) {
	src := makeBenchData(4096, 65)
	pa := EncodePoly(src)
	path := filepath.Join(t.TempDir(), "test.sillage")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := WriteBaked(f, pa); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	_ = f.Close()

	bf, err := OpenBaked(path)
	if err != nil {
		t.Fatalf("OpenBaked: %v", err)
	}
	defer bf.Close()

	for i, want := range src {
		if got := bf.Poly.Get(i); got != want {
			t.Fatalf("Baked.Get(%d) = %d, attendu %d", i, got, want)
		}
	}
}

func TestMortonCodebookBitSliceAndSIMD(t *testing.T) {
	code := MortonEncode2D(13, 27)
	x, y := MortonDecode2D(code)
	if x != 13 || y != 27 {
		t.Fatalf("MortonDecode2D = (%d, %d), attendu (13, 27)", x, y)
	}
	mat := make([]uint32, 16)
	mat[1*4+2] = 42
	reord := ReorderMorton2D(mat, 4, 4)
	if reord[MortonEncode2D(2, 1)] != 42 {
		t.Fatal("ReorderMorton2D incorrect")
	}

	// Codebook LUT L1/L2
	vecs := make([]float32, 4*32)
	for i := 0; i < 32; i++ {
		base := float32(i % 4)
		vecs[i*4+0] = base
		vecs[i*4+1] = base + 0.1
		vecs[i*4+2] = base + 0.2
		vecs[i*4+3] = base + 0.3
	}
	cb := BuildCodebookLUT(vecs, 4, 4, 8)
	idx := cb.Encode(vecs)
	rec := make([]float32, len(vecs))
	cb.Decode(idx, rec)
	for i := range vecs {
		diff := vecs[i] - rec[i]
		if diff < -0.05 || diff > 0.05 {
			t.Fatalf("Codebook erreur trop grande à %d: got %f want %f", i, rec[i], vecs[i])
		}
	}

	// BitSlice32 progressif
	src := make([]uint32, 64)
	src[0] = 0xFF000001
	src[5] = 0x0F000010
	bs := EncodeBitSlice32(src)
	var approx [64]uint32
	bs.DecodeProgressive(8, &approx)
	if approx[0] != 0xFF000000 || approx[5] != 0x0F000000 {
		t.Fatalf("DecodeProgressive(8) inattendu: %x %x", approx[0], approx[5])
	}
	bs.DecodeProgressive(32, &approx)
	if approx[0] != src[0] || approx[5] != src[5] {
		t.Fatalf("DecodeProgressive(32) inattendu: %x %x", approx[0], approx[5])
	}

	// SIMD DLL (sillage.dll)
	if sk := LoadSIMD("sillage.dll"); sk != nil {
		var pSrc, pOut [64]uint32
		var packed [32]uint8
		for i := 0; i < 64; i++ {
			pSrc[i] = uint32(i % 16)
		}
		sk.Pack4(&pSrc, &packed)
		sk.Unpack4(&packed, &pOut)
		for i := 0; i < 64; i++ {
			if pOut[i] != pSrc[i] {
				t.Fatalf("SIMD Unpack4[%d] = %d, attendu %d", i, pOut[i], pSrc[i])
			}
		}
	}
}

// Benchmarks comparatifs L3 (< 16 Mo) vs DRAM (> 16 Mo) face à un scan linéaire []uint32.
func BenchmarkLinearScan_L3_4MB(b *testing.B) {
	data := makeBenchData(1<<20, 80) // 4 Mo < L3 16 Mo
	b.SetBytes(int64(len(data) * 4))
	b.ResetTimer()
	var sum uint64
	for i := 0; i < b.N; i++ {
		for _, v := range data {
			sum += uint64(v)
		}
	}
	_ = sum
}

func BenchmarkSillagePoly_L3_4MB_80PctZeros(b *testing.B) {
	raw := makeBenchData(1<<20, 80) // 4 Mo logique
	pa := EncodePoly(raw)
	var dst [64]uint32
	b.SetBytes(int64(len(raw) * 4))
	b.ResetTimer()
	var sum uint64
	for i := 0; i < b.N; i++ {
		for z := 0; z < len(pa.Offsets); z++ {
			pa.DecodeZone(z, &dst)
			sum += uint64(dst[0] + dst[63])
		}
	}
	_ = sum
}

func BenchmarkLinearScan_DRAM_64MB(b *testing.B) {
	data := makeBenchData(16<<20, 80) // 64 Mo > L3 16 Mo
	b.SetBytes(int64(len(data) * 4))
	b.ResetTimer()
	var sum uint64
	for i := 0; i < b.N; i++ {
		for _, v := range data {
			sum += uint64(v)
		}
	}
	_ = sum
}

func BenchmarkSillagePoly_DRAM_64MB_80PctZeros(b *testing.B) {
	raw := makeBenchData(16<<20, 80) // 64 Mo logique
	pa := EncodePoly(raw)
	var dst [64]uint32
	b.SetBytes(int64(len(raw) * 4))
	b.ResetTimer()
	var sum uint64
	for i := 0; i < b.N; i++ {
		for z := 0; z < len(pa.Offsets); z++ {
			pa.DecodeZone(z, &dst)
			sum += uint64(dst[0] + dst[63])
		}
	}
	_ = sum
}
