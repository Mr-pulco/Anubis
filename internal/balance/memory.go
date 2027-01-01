package balance

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// MemoryItem représente une connaissance, préférence ou leçon apprise par Anubis.
type MemoryItem struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"` // "rule", "fact", "good", "avoid"
	Text      string `json:"text"`
	CreatedAt string `json:"created_at"`
}

// MemoryStore gère la mémoire long-terme persistante et le dataset de feedback 👍/👎.
type MemoryStore struct {
	mu      sync.RWMutex
	path    string
	dsPath  string
	items   []MemoryItem
}

func NewMemoryStore(dataDir string) *MemoryStore {
	m := &MemoryStore{
		path:   filepath.Join(dataDir, "memory.json"),
		dsPath: filepath.Join(dataDir, "feedback_dataset.jsonl"),
	}
	_ = m.load()
	return m
}

func (m *MemoryStore) load() error {
	b, err := os.ReadFile(m.path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	var list []MemoryItem
	if err := json.Unmarshal(b, &list); err != nil {
		return err
	}
	m.items = list
	return nil
}

func (m *MemoryStore) saveLocked() {
	_ = os.MkdirAll(filepath.Dir(m.path), 0o755)
	if b, err := json.MarshalIndent(m.items, "", "  "); err == nil {
		_ = os.WriteFile(m.path, b, 0o644)
	}
}

func (m *MemoryStore) Add(kind, text string) (MemoryItem, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return MemoryItem{}, fmt.Errorf("texte vide")
	}
	if len(text) > 500 {
		text = text[:500] + "..."
	}
	if kind == "" {
		kind = "fact"
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	for _, it := range m.items {
		if strings.EqualFold(it.Text, text) {
			return it, nil
		}
	}
	it := MemoryItem{
		ID:        fmt.Sprintf("mem_%d", time.Now().UnixNano()),
		Kind:      kind,
		Text:      text,
		CreatedAt: time.Now().Format(time.RFC3339),
	}
	m.items = append([]MemoryItem{it}, m.items...)
	if len(m.items) > 200 {
		m.items = m.items[:200]
	}
	m.saveLocked()
	return it, nil
}

func (m *MemoryStore) Delete(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := m.items[:0]
	for _, it := range m.items {
		if it.ID != id {
			out = append(out, it)
		}
	}
	m.items = out
	m.saveLocked()
}

func (m *MemoryStore) List() []MemoryItem {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]MemoryItem, len(m.items))
	copy(out, m.items)
	return out
}

// LearnFromMessage détecte les corrections ou consignes explicites pour enrichir la mémoire seul.
func (m *MemoryStore) LearnFromMessage(userMsg string) (MemoryItem, bool) {
	trimmed := strings.TrimSpace(userMsg)
	if len(trimmed) < 10 || len(trimmed) > 600 {
		return MemoryItem{}, false
	}
	low := strings.ToLower(trimmed)
	cues := []string{
		"retiens que", "n'oublie pas", "souviens-toi", "à l'avenir", "a l'avenir",
		"toujours ", "ne fais jamais", "ne jamais ", "désormais ", "desormais ",
		"non, utilise", "non utilise", "préfère toujours", "prefere toujours",
	}
	matched := false
	for _, c := range cues {
		if strings.Contains(low, c) {
			matched = true
			break
		}
	}
	if !matched {
		return MemoryItem{}, false
	}
	it, err := m.Add("rule", trimmed)
	return it, err == nil
}

// RecordFeedback enregistre un pouce levé (up) ou baissé (down) dans le dataset JSONL et la mémoire.
func (m *MemoryStore) RecordFeedback(prompt, reply, vote, note string) (MemoryItem, error) {
	_ = os.MkdirAll(filepath.Dir(m.dsPath), 0o755)
	rec := map[string]string{
		"timestamp": time.Now().Format(time.RFC3339),
		"vote":      vote,
		"prompt":    prompt,
		"reply":     reply,
		"note":      note,
	}
	if line, err := json.Marshal(rec); err == nil {
		if f, err := os.OpenFile(m.dsPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644); err == nil {
			_, _ = f.Write(append(line, '\n'))
			_ = f.Close()
		}
	}

	pShort := strings.TrimSpace(prompt)
	if len(pShort) > 90 {
		pShort = pShort[:90] + "..."
	}
	rShort := strings.TrimSpace(reply)
	if len(rShort) > 180 {
		rShort = rShort[:180] + "..."
	}

	if vote == "up" {
		txt := fmt.Sprintf("Réponse validée (👍) pour %q : %s", pShort, rShort)
		return m.Add("good", txt)
	}
	if strings.TrimSpace(note) != "" {
		txt := fmt.Sprintf("Correction (👎) pour %q : %s", pShort, strings.TrimSpace(note))
		return m.Add("avoid", txt)
	}
	txt := fmt.Sprintf("Approche rejetée (👎) pour %q : éviter %s", pShort, rShort)
	return m.Add("avoid", txt)
}

// BuildContext sélectionne les topK souvenirs les plus pertinents pour le prompt courant.
func (m *MemoryStore) BuildContext(query string, topK int) string {
	items := m.List()
	if len(items) == 0 || topK <= 0 {
		return ""
	}
	qWords := strings.Fields(strings.ToLower(query))
	type scored struct {
		it    MemoryItem
		score int
	}
	arr := make([]scored, 0, len(items))
	for idx, it := range items {
		sc := 0
		if it.Kind == "rule" || it.Kind == "avoid" {
			sc += 2 // Priorité aux règles utilisateur et erreurs à éviter
		}
		low := strings.ToLower(it.Text)
		for _, w := range qWords {
			if len(w) >= 3 && strings.Contains(low, w) {
				sc += 3
			}
		}
		if idx < 3 {
			sc += 1 // Légère priorité aux souvenirs les plus récents
		}
		arr = append(arr, scored{it: it, score: sc})
	}
	sort.SliceStable(arr, func(i, j int) bool { return arr[i].score > arr[j].score })
	if len(arr) > topK {
		arr = arr[:topK]
	}

	var b strings.Builder
	b.WriteString("\n\n[MÉMOIRE LONG-TERME ANUBIS — Leçons & préférences apprises]\n")
	for _, s := range arr {
		fmt.Fprintf(&b, "- [%s] %s\n", strings.ToUpper(s.it.Kind), s.it.Text)
	}
	return b.String()
}
