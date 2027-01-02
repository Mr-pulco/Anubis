package mire

import (
	"os"
	"path/filepath"
	"testing"
)

func TestEvalLogitsPointingValidated(t *testing.T) {
	logits := make([]float32, 32)
	logits[5] = 8.0
	logits[10] = 2.0
	logits[31] = 1.0

	balises := []Balise{
		{ID: 1, Kind: StaticID, TokenID: 5},
		{ID: 2, Kind: StaticID, TokenID: 10},
		{ID: 99, Kind: Fallback, TokenID: 31},
	}

	res, err := EvalLogits(FrameView{Logits: logits, KvEpoch: 2}, balises, 0.05)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.SelectedID != 1 || res.TriggerAutoReg || res.Margin < 0.90 {
		t.Fatalf("unexpected res: %+v", res)
	}
}

func TestEvalLogitsAmbiguousTriggersFallback(t *testing.T) {
	logits := make([]float32, 32)
	logits[5] = 4.02
	logits[10] = 4.00
	logits[31] = 1.00

	balises := []Balise{
		{ID: 1, Kind: StaticID, TokenID: 5},
		{ID: 2, Kind: StaticID, TokenID: 10},
		{ID: 99, Kind: Fallback, TokenID: 31},
	}

	res, err := EvalLogits(FrameView{Logits: logits, KvEpoch: 4}, balises, 0.05)
	if err != nil || !res.TriggerAutoReg {
		t.Fatalf("expected fallback, got err=%v res=%+v", err, res)
	}
}

func TestEvalLogitsExplicitFallbackBalise(t *testing.T) {
	logits := make([]float32, 32)
	logits[5] = 1.0
	logits[31] = 9.0

	balises := []Balise{
		{ID: 1, Kind: StaticID, TokenID: 5},
		{ID: 99, Kind: Fallback, TokenID: 31},
	}

	res, err := EvalLogits(FrameView{Logits: logits, KvEpoch: 2}, balises, 0.05)
	if err != nil || res.SelectedID != 99 || !res.TriggerAutoReg {
		t.Fatalf("expected id=99 fallback, got err=%v res=%+v", err, res)
	}
}

func TestEvalLogitsEpochMutationRejected(t *testing.T) {
	logits := make([]float32, 16)
	logits[1] = 5.0
	res, err := EvalLogits(FrameView{Logits: logits, KvEpoch: 3}, []Balise{{ID: 1, Kind: StaticID, TokenID: 1}}, 0.05)
	if err != ErrEpochMismatch || !res.RetryEpochMismatch || !res.TriggerAutoReg {
		t.Fatalf("expected epoch mismatch, got err=%v res=%+v", err, res)
	}
}

func TestNativeEngineLoadsAndHandlesNoBackend(t *testing.T) {
	dllPath := filepath.Join("..", "..", "anubis_core.dll")
	if _, err := os.Stat(dllPath); err != nil {
		t.Skip("anubis_core.dll absent")
	}
	eng := NewNativeEngine(dllPath)
	if !eng.IsLoaded() {
		t.Fatalf("anubis_core.dll chargée mais anubis_mire_eval introuvable")
	}
	res, err := eng.Evaluate([]Balise{{ID: 1, Kind: StaticID, TokenID: 1}}, 0.05)
	if err != ErrNoBackend || !res.TriggerAutoReg {
		t.Fatalf("expected ErrNoBackend, got err=%v res=%+v", err, res)
	}
}
