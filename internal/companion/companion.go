package companion

import (
	"math/rand"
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

// Tracker décide de façon organique et aléatoire quand Anubis réagit à l'activité PC.
type Tracker struct {
	mu            sync.Mutex
	rng           *rand.Rand
	lastApp       string
	lastTitle     string
	lastCommentAt time.Time
	nextAllowedAt time.Time
	lastThermalAt time.Time
	burstCount    int
	recent        []string
}

func NewTracker() *Tracker {
	return &Tracker{
		rng: rand.New(rand.NewSource(time.Now().UnixNano())),
	}
}

// ShouldReact évalue de façon stochastique si Anubis doit intervenir.
func (t *Tracker) ShouldReact(app, title string, gpuTemp, cpuTemp float64, force bool) (bool, string) {
	t.mu.Lock()
	defer t.mu.Unlock()

	now := time.Now()
	thermalCrit := (gpuTemp >= 84 || cpuTemp >= 92) && (t.lastThermalAt.IsZero() || now.Sub(t.lastThermalAt) >= 120*time.Second)

	if !force && !thermalCrit && !t.nextAllowedAt.IsZero() && now.Before(t.nextAllowedAt) {
		return false, "repos"
	}

	reason := ""
	switch {
	case force:
		reason = "demande directe"
	case thermalCrit:
		reason = "alerte thermique"
		t.lastThermalAt = now
	case t.burstCount > 0 && app != "" && !t.lastCommentAt.IsZero() && now.Sub(t.lastCommentAt) < 40*time.Second:
		reason = "rebond"
	case app != "" && !strings.EqualFold(app, t.lastApp):
		if t.lastApp == "" || t.rng.Float64() < 0.72 {
			reason = "changement d'application"
		}
	case title != "" && title != t.lastTitle && now.Sub(t.lastCommentAt) >= 60*time.Second:
		if t.rng.Float64() < 0.55 {
			reason = "changement d'activité"
		}
	case app != "" && now.Sub(t.lastCommentAt) >= 180*time.Second:
		if t.rng.Float64() < 0.45 {
			reason = "session prolongée"
		}
	}

	if reason == "" {
		return false, "silencieux"
	}
	return true, reason
}

// Record enregistre le commentaire et tire aléatoirement le prochain délai d'attente naturel.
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

	// Cadence organique : parfois il enchaîne (rebond 14-30s, max 1-2 fois), parfois normal (90-210s), parfois calme (4-7 min).
	roll := t.rng.Float64()
	var wait time.Duration
	switch {
	case roll < 0.22 && t.burstCount < 2:
		t.burstCount++
		wait = time.Duration(14+t.rng.Intn(17)) * time.Second
	case roll < 0.75:
		t.burstCount = 0
		wait = time.Duration(90+t.rng.Intn(121)) * time.Second
	default:
		t.burstCount = 0
		wait = time.Duration(240+t.rng.Intn(181)) * time.Second
	}
	t.nextAllowedAt = now.Add(wait)
}

// RecentComments retourne les derniers commentaires pour éviter que le modèle ne se répète.
func (t *Tracker) RecentComments() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]string, len(t.recent))
	copy(out, t.recent)
	return out
}
