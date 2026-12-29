package stt

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestEmptyAudioRejected(t *testing.T) {
	eng := NewEngine()
	defer eng.Close()
	if _, err := eng.Transcribe(context.Background(), nil, ".webm"); err == nil {
		t.Fatal("attendait une erreur sur audio vide")
	}
}

func TestTranscribeSampleOptional(t *testing.T) {
	if testing.Short() {
		t.Skip("skip live STT in -short")
	}
	samplePath := filepath.Join(os.TempDir(), "anubis_test.mp3")
	data, err := os.ReadFile(samplePath)
	if err != nil {
		t.Skipf("fichier test absent: %v", err)
	}
	eng := NewEngine()
	defer eng.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	txt, err := eng.Transcribe(ctx, data, ".mp3")
	if err != nil {
		t.Fatalf("erreur transcription: %v", err)
	}
	if txt == "" {
		t.Fatal("transcription vide")
	}
	t.Logf("Transcription: %q", txt)
}
