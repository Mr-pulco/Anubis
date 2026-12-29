package stt

import (
	"context"
	"testing"
)

func TestEmptyAudioRejected(t *testing.T) {
	eng := NewEngine()
	defer eng.Close()
	if _, err := eng.Transcribe(context.Background(), nil, ".webm"); err == nil {
		t.Fatal("attendait une erreur sur audio vide")
	}
}
