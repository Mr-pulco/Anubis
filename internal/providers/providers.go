package providers

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

// ExternalProvider représente une connexion vers une API LLM distante (Mistral, OpenRouter, Gemini, etc.).
type ExternalProvider struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Kind    string `json:"kind"` // mistral | openrouter | gemini | openai | custom
	BaseURL string `json:"base_url"`
	APIKey  string `json:"api_key"`
	Model   string `json:"model"`
}

// PublicProvider masque la clé API pour l'exposition HTTP/UI.
type PublicProvider struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	BaseURL   string `json:"base_url"`
	Model     string `json:"model"`
	HasAPIKey bool   `json:"has_api_key"`
	KeyMask   string `json:"key_mask,omitempty"`
}

// Manager gère les connexions API externes et le backend actif ("local" ou "provider:<id>").
type Manager struct {
	mu          sync.RWMutex
	storagePath string
	providers   map[string]ExternalProvider
	activeID    string // "" = local GGUF
}

func NewManager(storagePath string) *Manager {
	m := &Manager{
		storagePath: storagePath,
		providers:   make(map[string]ExternalProvider),
	}
	_ = m.load()
	return m
}

func (m *Manager) load() error {
	if m.storagePath == "" {
		return nil
	}
	raw, err := os.ReadFile(m.storagePath)
	if err != nil {
		return err
	}
	var disk struct {
		ActiveID  string             `json:"active_id"`
		Providers []ExternalProvider `json:"providers"`
	}
	if err := json.Unmarshal(raw, &disk); err != nil {
		return err
	}
	for _, p := range disk.Providers {
		if p.ID != "" {
			m.providers[p.ID] = p
		}
	}
	if disk.ActiveID != "" {
		if _, ok := m.providers[disk.ActiveID]; ok {
			m.activeID = disk.ActiveID
		}
	}
	return nil
}

func (m *Manager) saveLocked() {
	if m.storagePath == "" {
		return
	}
	list := make([]ExternalProvider, 0, len(m.providers))
	for _, p := range m.providers {
		list = append(list, p)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
	_ = os.MkdirAll(filepath.Dir(m.storagePath), 0o755)
	payload := struct {
		ActiveID  string             `json:"active_id"`
		Providers []ExternalProvider `json:"providers"`
	}{
		ActiveID:  m.activeID,
		Providers: list,
	}
	if data, err := json.MarshalIndent(payload, "", "  "); err == nil {
		_ = os.WriteFile(m.storagePath, data, 0o600)
	}
}

func sanitizeID(raw string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(raw)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			b.WriteRune(r)
		} else if r == ' ' {
			b.WriteByte('_')
		}
	}
	return strings.Trim(b.String(), "_-")
}

func maskKey(k string) string {
	if len(k) <= 8 {
		if k == "" {
			return ""
		}
		return "****"
	}
	return k[:4] + "..." + k[len(k)-4:]
}

func defaultURLForKind(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "mistral":
		return "https://api.mistral.ai/v1"
	case "openrouter":
		return "https://openrouter.ai/api/v1"
	case "gemini":
		return "https://generativelanguage.googleapis.com/v1beta/openai"
	case "openai":
		return "https://api.openai.com/v1"
	default:
		return ""
	}
}

func (m *Manager) Upsert(p ExternalProvider) (PublicProvider, error) {
	p.Name = strings.TrimSpace(p.Name)
	p.Kind = strings.ToLower(strings.TrimSpace(p.Kind))
	p.BaseURL = strings.TrimRight(strings.TrimSpace(p.BaseURL), "/")
	p.Model = strings.TrimSpace(p.Model)
	p.APIKey = strings.TrimSpace(p.APIKey)

	if p.Name == "" {
		return PublicProvider{}, fmt.Errorf("nom du provider requis")
	}
	if p.BaseURL == "" {
		p.BaseURL = defaultURLForKind(p.Kind)
	}
	if p.BaseURL == "" {
		return PublicProvider{}, fmt.Errorf("base_url requise")
	}
	if p.Model == "" {
		return PublicProvider{}, fmt.Errorf("nom du modèle requis")
	}
	id := sanitizeID(p.ID)
	if id == "" {
		id = sanitizeID(p.Name)
	}
	if id == "" {
		return PublicProvider{}, fmt.Errorf("identifiant invalide")
	}
	p.ID = id

	m.mu.Lock()
	defer m.mu.Unlock()
	if prev, ok := m.providers[id]; ok && p.APIKey == "" {
		p.APIKey = prev.APIKey
	}
	m.providers[id] = p
	m.saveLocked()
	return toPublic(p), nil
}

func (m *Manager) Delete(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.providers, id)
	if m.activeID == id {
		m.activeID = ""
	}
	m.saveLocked()
}

func (m *Manager) SetActive(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if id == "" || id == "local" {
		m.activeID = ""
		m.saveLocked()
		return nil
	}
	if _, ok := m.providers[id]; !ok {
		return fmt.Errorf("provider %q introuvable", id)
	}
	m.activeID = id
	m.saveLocked()
	return nil
}

func (m *Manager) Get(id string) (ExternalProvider, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	p, ok := m.providers[id]
	return p, ok
}

func (m *Manager) Active() (ExternalProvider, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.activeID == "" {
		return ExternalProvider{}, false
	}
	p, ok := m.providers[m.activeID]
	return p, ok
}

func (m *Manager) ActiveID() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.activeID == "" {
		return "local"
	}
	return m.activeID
}

func (m *Manager) List() []PublicProvider {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]PublicProvider, 0, len(m.providers))
	for _, p := range m.providers {
		out = append(out, toPublic(p))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func toPublic(p ExternalProvider) PublicProvider {
	return PublicProvider{
		ID:        p.ID,
		Name:      p.Name,
		Kind:      p.Kind,
		BaseURL:   p.BaseURL,
		Model:     p.Model,
		HasAPIKey: p.APIKey != "",
		KeyMask:   maskKey(p.APIKey),
	}
}
