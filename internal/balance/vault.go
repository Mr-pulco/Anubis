package balance

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// VaultEntry décrit un fichier stocké de façon persistante dans le coffre Anubis.
type VaultEntry struct {
	Name       string `json:"name"`
	SafeName   string `json:"safe_name"`
	Size       int    `json:"size"`
	Lines      int    `json:"lines"`
	Summary    string `json:"summary"`
	PinnedFull bool   `json:"pinned_full"`
	UpdatedAt  string `json:"updated_at"`
}

// VaultStore gère le stockage persistant des fichiers envoyés au prompt
// avec deux niveaux d'injection : résumé par défaut, ou contenu complet à la demande.
type VaultStore struct {
	mu      sync.RWMutex
	dir     string
	entries map[string]VaultEntry
}

func NewVaultStore(dir string) *VaultStore {
	v := &VaultStore{
		dir:     dir,
		entries: make(map[string]VaultEntry),
	}
	_ = v.load()
	return v
}

func sanitizeVaultName(name string) string {
	base := filepath.Base(strings.TrimSpace(name))
	if base == "" || base == "." || base == ".." {
		return "fichier.txt"
	}
	var b strings.Builder
	for _, r := range base {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '_' || r == '-' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	return b.String()
}

func (v *VaultStore) indexPath() string {
	return filepath.Join(v.dir, "index.json")
}

func (v *VaultStore) filesDir() string {
	return filepath.Join(v.dir, "files")
}

func (v *VaultStore) load() error {
	raw, err := os.ReadFile(v.indexPath())
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	var list []VaultEntry
	if err := json.Unmarshal(raw, &list); err != nil {
		return err
	}
	for _, e := range list {
		if e.Name != "" {
			v.entries[e.Name] = e
		}
	}
	return nil
}

func (v *VaultStore) saveLocked() {
	list := make([]VaultEntry, 0, len(v.entries))
	for _, e := range v.entries {
		list = append(list, e)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].UpdatedAt > list[j].UpdatedAt })
	_ = os.MkdirAll(v.dir, 0o755)
	if b, err := json.MarshalIndent(list, "", "  "); err == nil {
		_ = os.WriteFile(v.indexPath(), b, 0o644)
	}
}

var sigRe = regexp.MustCompile(`^(func |type |class |def |async def |fn |struct |enum |export |import |#|package )`)

// buildVaultSummary extrait un résumé compact (structure, titres, signatures) sans garder tout le texte.
func buildVaultSummary(content string) (linesCount int, summary string) {
	norm := strings.ReplaceAll(content, "\r\n", "\n")
	lines := strings.Split(norm, "\n")
	linesCount = len(lines)

	var highlights []string
	for _, l := range lines {
		t := strings.TrimSpace(l)
		if t == "" {
			continue
		}
		if len(highlights) < 2 || sigRe.MatchString(t) {
			if len(t) > 95 {
				t = t[:95] + "..."
			}
			highlights = append(highlights, t)
			if len(highlights) >= 6 {
				break
			}
		}
	}
	summary = strings.Join(highlights, " | ")
	if len(summary) > 420 {
		summary = summary[:420] + "..."
	}
	if summary == "" {
		summary = "(fichier vide)"
	}
	return linesCount, summary
}

// SaveFile stocke le fichier complet sur disque et enregistre son résumé dans l'index.
func (v *VaultStore) SaveFile(name, content string) (VaultEntry, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		name = fmt.Sprintf("fichier_%d.txt", time.Now().Unix())
	}
	safe := sanitizeVaultName(name)
	_ = os.MkdirAll(v.filesDir(), 0o755)
	if err := os.WriteFile(filepath.Join(v.filesDir(), safe), []byte(content), 0o644); err != nil {
		return VaultEntry{}, err
	}

	lines, sum := buildVaultSummary(content)

	v.mu.Lock()
	defer v.mu.Unlock()
	prev := v.entries[name]
	entry := VaultEntry{
		Name:       name,
		SafeName:   safe,
		Size:       len(content),
		Lines:      lines,
		Summary:    sum,
		PinnedFull: prev.PinnedFull,
		UpdatedAt:  time.Now().Format(time.RFC3339),
	}
	v.entries[name] = entry
	v.saveLocked()
	return entry, nil
}

// ReadFile lit le contenu complet d'un fichier du coffre.
func (v *VaultStore) ReadFile(name string) (string, error) {
	v.mu.RLock()
	e, ok := v.entries[name]
	v.mu.RUnlock()
	if !ok {
		return "", fmt.Errorf("fichier %q introuvable dans le coffre", name)
	}
	b, err := os.ReadFile(filepath.Join(v.filesDir(), e.SafeName))
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// SetPinnedFull active ou désactive la rétention complète en mémoire d'un fichier du coffre.
func (v *VaultStore) SetPinnedFull(name string, full bool) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	e, ok := v.entries[name]
	if !ok {
		return fmt.Errorf("fichier %q introuvable", name)
	}
	e.PinnedFull = full
	e.UpdatedAt = time.Now().Format(time.RFC3339)
	v.entries[name] = e
	v.saveLocked()
	return nil
}

// Delete supprime un fichier du coffre.
func (v *VaultStore) Delete(name string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if e, ok := v.entries[name]; ok {
		_ = os.Remove(filepath.Join(v.filesDir(), e.SafeName))
		delete(v.entries, name)
		v.saveLocked()
	}
}

// List retourne les fichiers du coffre triés par date décroissante.
func (v *VaultStore) List() []VaultEntry {
	v.mu.RLock()
	defer v.mu.RUnlock()
	out := make([]VaultEntry, 0, len(v.entries))
	for _, e := range v.entries {
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UpdatedAt > out[j].UpdatedAt })
	return out
}

func wantsDeepRead(prompt string) bool {
	low := strings.ToLower(prompt)
	cues := []string{
		"lis mieux", "lire mieux", "en entier", "tout en memoire", "tout en mémoire",
		"garde tout", "garder tout", "contenu complet", "lis completement", "lis complètement",
		"lire completement", "lire complètement", "memoire complete", "mémoire complète",
	}
	for _, c := range cues {
		if strings.Contains(low, c) {
			return true
		}
	}
	return false
}

// BuildContext construit le bloc système pour le coffre :
// résumé par défaut, ou contenu complet si PinnedFull (ou si l'utilisateur demande de lire mieux).
func (v *VaultStore) BuildContext(userPrompt string) string {
	list := v.List()
	if len(list) == 0 {
		return ""
	}

	if wantsDeepRead(userPrompt) {
		lowPrompt := strings.ToLower(userPrompt)
		matchedAny := false
		for _, e := range list {
			if strings.Contains(lowPrompt, strings.ToLower(e.Name)) {
				_ = v.SetPinnedFull(e.Name, true)
				matchedAny = true
			}
		}
		if !matchedAny && len(list) > 0 {
			// Si aucun nom exact n'est cité, passe le fichier le plus récent en lecture complète
			_ = v.SetPinnedFull(list[0].Name, true)
		}
		list = v.List()
	}

	var b strings.Builder
	b.WriteString("\n\n[COFFRE DE FICHIERS PERSISTANT (Vault)]\n")
	b.WriteString("Ces fichiers sont sauvegardés en permanence. Par défaut tu ne retiens que leur résumé ; ceux marqués MEMOIRE COMPLETE sont chargés intégralement.\n")
	for _, e := range list {
		if e.PinnedFull {
			if full, err := v.ReadFile(e.Name); err == nil {
				if len(full) > 24000 {
					full = full[:24000] + "\n... (tronqué à 24 Ko)"
				}
				fmt.Fprintf(&b, "\n--- [MEMOIRE COMPLETE: %s (%d lignes)] ---\n%s\n", e.Name, e.Lines, full)
				continue
			}
		}
		fmt.Fprintf(&b, "- [RESUME] %s (%d lignes, %.1f Ko) : %s\n", e.Name, e.Lines, float64(e.Size)/1024.0, e.Summary)
	}
	return b.String()
}
