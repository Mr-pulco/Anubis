package mire

import (
	"os"
	"path/filepath"
	"testing"
)

func TestEvalLogitsPointingValidated(t *testing.T) {
	logits := make([]float32, 32)
	logits[5] = 8.0  // BALISE_CODE
	logits[10] = 2.0 // BALISE_WEB
	logits[31] = 1.0 // BALISE_FALLBACK

	balises := []Balise{
		{ID: 1, Kind: StaticID, TokenID: 5},
		{ID: 2, Kind: StaticID, TokenID: 10},
		{ID: 99, Kind: Fallback, TokenID: 31},
	}

	res, err := EvalLogits(FrameView{Logits: logits, KvEpoch: 2}, balises, 0.05)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.SelectedID != 1 {
		t.Fatalf("expected SelectedID=1, got %d", res.SelectedID)
	}
	if res.TriggerAutoReg {
		t.Fatalf("expected TriggerAutoReg=false, got true (margin=%.4f)", res.Margin)
	}
	if res.Margin < 0.90 {
		t.Fatalf("expected strong margin >= 0.90, got %.4f", res.Margin)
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
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !res.TriggerAutoReg {
		t.Fatalf("expected TriggerAutoReg=true when margin=%.4f < 0.05", res.Margin)
	}
}

func TestEvalLogitsExplicitFallbackBalise(t *testing.T) {
	logits := make([]float32, 32)
	logits[5] = 1.0
	logits[31] = 9.0 // BALISE_FALLBACK gagne largement

	balises := []Balise{
		{ID: 1, Kind: StaticID, TokenID: 5},
		{ID: 99, Kind: Fallback, TokenID: 31},
	}

	res, err := EvalLogits(FrameView{Logits: logits, KvEpoch: 2}, balises, 0.05)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.SelectedID != 99 || !res.TriggerAutoReg {
		t.Fatalf("expected SelectedID=99 with TriggerAutoReg=true, got id=%d trig=%v", res.SelectedID, res.TriggerAutoReg)
	}
}

func TestEvalLogitsEpochMutationRejected(t *testing.T) {
	logits := make([]float32, 16)
	logits[1] = 5.0
	res, err := EvalLogits(FrameView{Logits: logits, KvEpoch: 3}, []Balise{{ID: 1, Kind: StaticID, TokenID: 1}}, 0.05)
	if err != ErrEpochMismatch {
		t.Fatalf("expected ErrEpochMismatch, got %v", err)
	}
	if !res.RetryEpochMismatch || !res.TriggerAutoReg {
		t.Fatalf("expected RetryEpochMismatch=true and TriggerAutoReg=true")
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
	// Sans modèle llama chargé, anubis_mire_eval doit retourner ErrNoBackend proprement et TriggerAutoReg=true
	res, err := eng.Evaluate([]Balise{{ID: 1, Kind: StaticID, TokenID: 1}}, 0.05)
	if err != ErrNoBackend {
		t.Fatalf("expected ErrNoBackend without loaded model, got err=%v res=%+v", err, res)
	}
	if !res.TriggerAutoReg {
		t.Fatalf("expected TriggerAutoReg=true on ErrNoBackend")
	}
}
