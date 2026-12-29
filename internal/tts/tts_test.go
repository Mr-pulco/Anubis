package tts

import (
	"context"
	"testing"
	"time"
)

func TestAvailableVoices(t *testing.T) {
	voices := AvailableVoices()
	if len(voices) == 0 {
		t.Fatal("aucune voix disponible")
	}
	if voices[0].ID != "fr-FR-HenriNeural" || voices[0].Gender != "male" {
		t.Fatalf("première voix inattendue: %+v", voices[0])
	}
}

func TestGenerateSecMsGEC(t *testing.T) {
	got := generateSecMsGEC(time.Unix(1700000000, 0).UTC())
	if len(got) != 64 {
		t.Fatalf("longueur Sec-MS-GEC invalide: %d", len(got))
	}
}

func TestSynthesizeLiveOptional(t *testing.T) {
	if testing.Short() {
		t.Skip("skip live TTS in -short")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	mp3, err := Synthesize(ctx, "Bonjour, je suis Anubis.", "fr-FR-HenriNeural", "+0%", "+0Hz")
	if err != nil {
		t.Skipf("TTS réseau indisponible dans cet environnement: %v", err)
	}
	if len(mp3) < 1024 {
		t.Fatalf("audio MP3 trop court: %d octets", len(mp3))
	}
}
