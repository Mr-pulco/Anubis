package ecume

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNativeEcumeBM25AndChronologicalOrder(t *testing.T) {
	dllPath := filepath.Join("..", "..", "anubis_core.dll")
	if _, err := os.Stat(dllPath); err != nil {
		t.Skip("anubis_core.dll absent")
	}
	ec := NewNativeCompactor(dllPath)
	if !ec.IsLoaded() {
		t.Fatalf("anubis_ecume_compact introuvable dans anubis_core.dll")
	}

	spans := [][]uint32{
		{1, 2, 3},
		{10, 11, 12, 13},
		{42, 43, 44, 42},
		{20, 21, 22, 23},
		{99, 100},
	}
	pinned := []bool{true, false, false, false, true}
	query := []uint32{42, 43}

	kept, totalToks, err := ec.Compact(query, spans, pinned, 9)
	if err != nil {
		t.Fatalf("Compact failed: %v", err)
	}
	if totalToks != 9 {
		t.Fatalf("expected 9 tokens, got %d (kept=%v)", totalToks, kept)
	}
	if len(kept) != 3 || kept[0] != 0 || kept[1] != 2 || kept[2] != 4 {
		t.Fatalf("expected chronological indices [0 2 4], got %v", kept)
	}
}
