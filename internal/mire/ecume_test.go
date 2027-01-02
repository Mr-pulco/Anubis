package mire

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
	ec := NewNativeEcume(dllPath)
	if !ec.IsLoaded() {
		t.Fatalf("anubis_ecume_compact introuvable dans anubis_core.dll")
	}

	// Span 0: système pinned (3 toks)
	// Span 1: bruit (4 toks)
	// Span 2: pertinent BM25 (tokens 42, 43) (4 toks)
	// Span 3: bruit récent (4 toks)
	// Span 4: sonde finale pinned (2 toks)
	spans := [][]uint32{
		{1, 2, 3},
		{10, 11, 12, 13},
		{42, 43, 44, 42},
		{20, 21, 22, 23},
		{99, 100},
	}
	pinned := []bool{true, false, false, false, true}
	query := []uint32{42, 43}

	// Budget = 9 tokens -> pinned (3 + 2 = 5) + 1 span non-pinned de 4 tokens (span 2 grâce à BM25)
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
