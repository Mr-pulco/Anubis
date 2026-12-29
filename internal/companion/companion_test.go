package companion

import (
	"testing"
)

func TestSanitizeTitle(t *testing.T) {
	if got := sanitizeTitle("Bitwarden - Coffre"); got != "[fenêtre privée]" {
		t.Fatalf("titre sensible non masqué: %q", got)
	}
	if got := sanitizeTitle("Visual Studio Code - main.go"); got != "Visual Studio Code - main.go" {
		t.Fatalf("titre normal altéré: %q", got)
	}
}

func TestTrackerCooldownAndTrigger(t *testing.T) {
	tr := NewTracker()
	ok, reason := tr.ShouldReact("Code", "main.go", 55, 70, false)
	if !ok || reason == "" {
		t.Fatalf("devrait réagir au premier contexte, got ok=%v reason=%q", ok, reason)
	}
	tr.Record("Code", "main.go", "Tu codes encore ?")

	ok, _ = tr.ShouldReact("brave", "YouTube", 55, 70, false)
	if ok {
		t.Fatal("ne devrait pas réagir immédiatement pendant la fenêtre de repos aléatoire (min 14s)")
	}
	ok, _ = tr.ShouldReact("brave", "YouTube", 55, 70, true)
	if !ok {
		t.Fatal("force=true doit toujours réagir")
	}
}
