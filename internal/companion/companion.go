package companion

import (
	"strings"
	"sync"
	"time"
)

var sensitiveKeywords = []string{
	"password", "mot de passe", "bitwarden", "keepass", "1password",
	"login", "connexion", "banque", "bank", "incognito", "inprivate",
	"navigation privée", "private browsing", "secret", "token", "recovery",
}

func sanitizeTitle(title string) string {
	title = strings.TrimSpace(title)
	if title == "" {
		return ""
	}
	low := strings.ToLower(title)
	for _, kw := range sensitiveKeywords {
		if strings.Contains(low, kw) {
			return "[fenêtre privée]"
		}
	}
	runes := []rune(title)
	if len(runes) > 80 {
		return string(runes[:80]) + "..."
	}
	return title
}

// Tracker décide quand Anubis doit réagir à l'activité PC sans spammer.
type Tracker struct {
	mu            sync.Mutex
	lastApp       string
	lastTitle     string
	lastCommentAt time.Time
	lastThermalAt time.Time
	recent        []string
}

func NewTracker() *Tracker {
	return &Tracker{}
}

// ShouldReact évalue si le contexte mérite un commentaire spontané.
func (t *Tracker) ShouldReact(app, title string, gpuTemp, cpuTemp float64, force bool) (bool, string) {
	t.mu.Lock()
	defer t.mu.Unlock()

	now := time.Now()
	if !force && !t.lastCommentAt.IsZero() && now.Sub(t.lastCommentAt) < 55*time.Second {
		return false, "cooldown"
	}

	reason := ""
	switch {
	case force:
		reason = "demande directe"
	case (gpuTemp >= 82 || cpuTemp >= 90) && (t.lastThermalAt.IsZero() || now.Sub(t.lastThermalAt) >= 90*time.Second):
		reason = "alerte thermique"
		t.lastThermalAt = now
	case app != "" && !strings.EqualFold(app, t.lastApp):
		reason = "changement d'application"
	case title != "" && title != t.lastTitle && now.Sub(t.lastCommentAt) >= 75*time.Second:
		reason = "changement d'activité"
	case app != "" && now.Sub(t.lastCommentAt) >= 180*time.Second:
		reason = "session prolongée"
	}

	if reason == "" {
		return false, "aucun changement"
	}
	return true, reason
}

// Record marque qu'un commentaire vient d'être généré pour éviter les doublons.
func (t *Tracker) Record(app, title, comment string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := time.Now()
	t.lastApp = app
	t.lastTitle = title
	t.lastCommentAt = now
	if comment != "" {
		t.recent = append(t.recent, comment)
		if len(t.recent) > 4 {
			t.recent = t.recent[len(t.recent)-4:]
		}
	}
}

// RecentComments retourne les derniers commentaires pour éviter que le modèle ne se répète.
func (t *Tracker) RecentComments() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]string, len(t.recent))
	copy(out, t.recent)
	return out
}
