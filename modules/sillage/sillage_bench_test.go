package sillage

import (
	"os"
	"path/filepath"
	"testing"
)

func BenchmarkEncodePolySparse(b *testing.B) {
	src := make([]uint32, 65536)
	for i := 0; i < len(src); i += 17 {
		src[i] = uint32(i + 1)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = EncodePoly(src)
	}
}

func BenchmarkPolyDecodeZone(b *testing.B) {
	src := make([]uint32, 4096)
	for i := 0; i < len(src); i += 9 {
		src[i] = uint32(i + 42)
	}
	pa := EncodePoly(src)
	var dst [64]uint32
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		pa.DecodeZone(i%len(pa.Offsets), &dst)
	}
}

func BenchmarkCodebookEncodeDecode(b *testing.B) {
	data := make([]float32, 256*4)
	for i := range data {
		data[i] = float32(i%37) * 0.1
	}
	cb := BuildCodebookLUT(data, 4, 64, 6)
	dst := make([]float32, len(data))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		codes := cb.Encode(data)
		cb.Decode(codes, dst)
	}
}

func TestOpenBakedDirect(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "direct.sillage")
	src := make([]uint32, 2048)
	for i := range src {
		if i%5 == 0 {
			src[i] = uint32(i*7 + 3)
		}
	}
	pa := EncodePoly(src)
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := WriteBaked(f, pa); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	_ = f.Close()

	bf, err := OpenBakedDirect(path)
	if err != nil {
		t.Fatalf("OpenBakedDirect: %v", err)
	}
	defer bf.Close()
	if bf.Poly.Length != len(src) {
		t.Fatalf("Length=%d want=%d", bf.Poly.Length, len(src))
	}
	for i := 0; i < len(src); i += 15 {
		if got := bf.Poly.Get(i); got != src[i] {
			t.Fatalf("Get(%d)=%d want=%d", i, got, src[i])
		}
	}
}
