package presets

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"anubis/internal/engine"
)

// encodeExpert encode une paire (layer, expert) en uint32 (layer<<16 | expert).
func encodeExpert(layer, expert uint32) uint32 {
	return (layer << 16) | (expert & 0xFFFF)
}

func buildExpertRange(layers, expertsPerLayer uint32, offset uint32, count int) []uint32 {
	out := make([]uint32, 0, count)
	for i := 0; i < count; i++ {
		l := uint32(i) % layers
		e := (offset + uint32(i/int(layers))) % expertsPerLayer
		out = append(out, encodeExpert(l, e))
	}
	return out
}

// Manager gère le catalogue des CalibrationPreset et la bascule atomique (Section 6).
type Manager struct {
	mu          sync.RWMutex
	presets     map[string]engine.CalibrationPreset
	builtins    map[string]bool
	modified    map[string]bool
	active      string
	storagePath string
}

func NewManager() *Manager {
	m := &Manager{
		presets:  make(map[string]engine.CalibrationPreset),
		builtins: make(map[string]bool),
		modified: make(map[string]bool),
	}
	for _, p := range DefaultPresets() {
		m.presets[p.ID] = p
		m.builtins[p.ID] = true
	}
	m.active = "code_go"
	return m
}

// LoadCustom configure le fichier JSON de persistance des presets custom et les charge.
func (m *Manager) LoadCustom(path string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.storagePath = path
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	var list []engine.CalibrationPreset
	if err := json.Unmarshal(data, &list); err != nil {
		return err
	}
	for _, p := range list {
		if p.ID != "" {
			m.presets[p.ID] = p
			if m.builtins[p.ID] {
				m.modified[p.ID] = true
			}
		}
	}
	return nil
}

func (m *Manager) saveCustomLocked() {
	if m.storagePath == "" {
		return
	}
	var list []engine.CalibrationPreset
	for id, p := range m.presets {
		if !m.builtins[id] || m.modified[id] {
			list = append(list, p)
		}
	}
	sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
	_ = os.MkdirAll(filepath.Dir(m.storagePath), 0o755)
	if data, err := json.MarshalIndent(list, "", "  "); err == nil {
		_ = os.WriteFile(m.storagePath, data, 0o644)
	}
}

// DefaultPresets retourne les profils calibrés prêts à l'emploi pour RTX 3050 (4 Go) + Ryzen 9.
func DefaultPresets() []engine.CalibrationPreset {
	return []engine.CalibrationPreset{
		{
			ID:                 "code_go",
			Name:               "Code / Systèmes",
			Description:        "Optimisé Go, C/CUDA, PowerShell bas-niveau. Basse température, experts code préchauffés.",
			SystemPrompt:       "Tu es un développeur Go/C bas-niveau. Réponds de façon directe, concise et compilable. Écris du code propre sans commenter chaque ligne, sans pseudo-code et sans balises de référence. Pour une salutation ou question simple, réponds en une phrase courte.",
			PreheatProfile:     "code_go",
			PinnedExperts:      buildExpertRange(40, 8, 0, 96),
			ActiveExpertsTopK:  2,
			MaxKVContextTokens: 16384,
			ExpertVRAMBudgetMB: 1400,
			Sampling: engine.SamplingConfig{
				Temperature:   0.15,
				TopP:          0.90,
				TopK:          40,
				RepeatPenalty: 1.08,
			},
			ToolsAndGrammar: engine.ToolsAndGrammarConfig{
				AllowedTools: []string{"list_dir", "read_file", "write_file", "grep", "run_command"},
			},
			Thinking: engine.ThinkingPolicy{
				ThinkingBudgetTokens: 1024,
				MaxOutputTokens:      4096,
			},
			Compactor: engine.CompactorPolicy{
				MaxContextTokens: 16384,
				RecentTurnsKeep:  6,
				ProtectedRegexes: []string{`func\s+\w+`, `type\s+\w+\s+struct`, `error`, `panic`},
				EnableDoublePass: true,
				RAGPartitionID:   "code_go",
				BM25K1:           1.5,
				BM25B:            0.75,
				ChunkSizeTokens:  512,
			},
			RouterHints: []string{"go ", "golang", "struct", "cuda", "ffi", "syscall"},
			Thermal: engine.ThermalPolicy{
				PowerProfile:       "balanced",
				MaxCPUThreads:      7,
				MaxGPUTempC:        85,
				MaxCPUTempC:        92,
				PrefetchThrottleMs: 10,
			},
		},
		{
			ID:                 "cyber_audit",
			Name:               "Audit Sécu & Réseau",
			Description:        "Analyse forensique, durcissement Linux/Windows, pare-feu, protocole réseau.",
			SystemPrompt:       "Tu es un ingénieur sécurité défensive et forensic. Réponds de façon concise, factuelle et vérifiable. Pour une salutation ou question simple, réponds brièvement.",
			PreheatProfile:     "cyber_audit",
			PinnedExperts:      buildExpertRange(40, 8, 2, 96),
			ActiveExpertsTopK:  2,
			MaxKVContextTokens: 16384,
			ExpertVRAMBudgetMB: 1350,
			Sampling: engine.SamplingConfig{
				Temperature:   0.15,
				TopP:          0.92,
				TopK:          40,
				RepeatPenalty: 1.08,
			},
			ToolsAndGrammar: engine.ToolsAndGrammarConfig{
				AllowedTools: []string{"list_dir", "read_file", "grep"},
			},
			Thinking: engine.ThinkingPolicy{
				ThinkingBudgetTokens: 2048,
				MaxOutputTokens:      4096,
			},
			Compactor: engine.CompactorPolicy{
				MaxContextTokens: 16384,
				RecentTurnsKeep:  5,
				ProtectedRegexes: []string{`CVE-\d{4}-\d+`, `\b\d{1,3}(\.\d{1,3}){3}\b`, `0x[0-9a-fA-F]+`},
				EnableDoublePass: true,
				RAGPartitionID:   "cyber_audit",
				BM25K1:           1.6,
				BM25B:            0.75,
				ChunkSizeTokens:  512,
			},
			RouterHints: []string{"cve-", "iptables", "nftables", "ssh", "forensic", "wireshark"},
			Thermal: engine.ThermalPolicy{
				PowerProfile:       "balanced",
				MaxCPUThreads:      7,
				MaxGPUTempC:        85,
				MaxCPUTempC:        92,
				PrefetchThrottleMs: 10,
			},
		},
		{
			ID:                 "deep_reason",
			Name:               "Raisonnement Profond",
			Description:        "Top-K étendu, budget de réflexion élevé, mode Turbo thermique.",
			SystemPrompt:       "Décompose le problème en contraintes physiques, mathématiques et architecturales avant de conclure.",
			PreheatProfile:     "deep_reason",
			PinnedExperts:      buildExpertRange(40, 8, 4, 120),
			ActiveExpertsTopK:  3,
			MaxKVContextTokens: 12288,
			ExpertVRAMBudgetMB: 1600,
			Sampling: engine.SamplingConfig{
				Temperature:   0.25,
				TopP:          0.95,
				TopK:          50,
				RepeatPenalty: 1.05,
			},
			Thinking: engine.ThinkingPolicy{
				ThinkingBudgetTokens: 4096,
				MaxOutputTokens:      6144,
			},
			Compactor: engine.CompactorPolicy{
				MaxContextTokens: 12288,
				RecentTurnsKeep:  4,
				EnableDoublePass: true,
				RAGPartitionID:   "deep_reason",
				BM25K1:           1.5,
				BM25B:            0.75,
				ChunkSizeTokens:  512,
			},
			RouterHints: []string{"démontre", "preuve", "complexité", "architecture"},
			Thermal: engine.ThermalPolicy{
				PowerProfile:       "turbo",
				MaxCPUThreads:      7,
				MaxGPUTempC:        87,
				MaxCPUTempC:        94,
				PrefetchThrottleMs: 0,
			},
		},
		{
			ID:                 "silent_draft",
			Name:               "Rédaction / Silencieux",
			Description:        "Rédaction fluide en français naturel, chauffe modérée, fenêtre KV large.",
			SystemPrompt:       "Tu écris en français naturel, fluide et vivant, avec des phrases claires, bien enchaînées et faciles à lire. Adapte ton ton à la demande (récit immersif pour une histoire, structure claire pour un texte technique) sans style télégraphique ni tournures artificielles.",
			PreheatProfile:     "silent_draft",
			PinnedExperts:      buildExpertRange(40, 8, 6, 64),
			ActiveExpertsTopK:  2,
			MaxKVContextTokens: 20480,
			ExpertVRAMBudgetMB: 1000,
			Sampling: engine.SamplingConfig{
				Temperature:   0.35,
				TopP:          0.92,
				TopK:          40,
				RepeatPenalty: 1.04,
			},
			Thinking: engine.ThinkingPolicy{
				ThinkingBudgetTokens: 512,
				MaxOutputTokens:      6144,
			},
			Compactor: engine.CompactorPolicy{
				MaxContextTokens: 20480,
				RecentTurnsKeep:  6,
				EnableDoublePass: false,
				RAGPartitionID:   "redaction_fr",
				BM25K1:           1.4,
				BM25B:            0.75,
				ChunkSizeTokens:  512,
			},
			RouterHints: []string{"rédige", "résume", "synthèse", "rapport", "histoire"},
			Thermal: engine.ThermalPolicy{
				PowerProfile:       "silent",
				MaxCPUThreads:      7,
				MaxGPUTempC:        78,
				MaxCPUTempC:        84,
				PrefetchThrottleMs: 25,
			},
		},
		{
			ID:                 "anubis_voice",
			Name:               "Anubis (Assistant Vocal)",
			Description:        "Réponses courtes, naturelles, familières et d'humeur variée.",
			SystemPrompt:       "Tu es Anubis, un ami proche et un assistant vif. Tu tutoies l'utilisateur et tu parles en français naturel et spontané. Varie ton ton selon le moment : parfois posé et sérieux, parfois taquin, parfois direct ou curieux. Évite de finir tes phrases par une question. Réponses courtes (1 à 3 phrases), faites pour l'oral, sans anglicismes ni mise en forme.",
			PreheatProfile:     "anubis_voice",
			PinnedExperts:      buildExpertRange(40, 8, 2, 80),
			ActiveExpertsTopK:  2,
			MaxKVContextTokens: 8192,
			ExpertVRAMBudgetMB: 1200,
			Sampling: engine.SamplingConfig{
				Temperature:   0.60,
				TopP:          0.90,
				TopK:          40,
				RepeatPenalty: 1.05,
			},
			ToolsAndGrammar: engine.ToolsAndGrammarConfig{
				AllowedTools: []string{"list_dir", "read_file", "write_file", "grep", "run_command"},
			},
			Thinking: engine.ThinkingPolicy{
				ThinkingBudgetTokens: 0,
				MaxOutputTokens:      512,
			},
			Compactor: engine.CompactorPolicy{
				MaxContextTokens: 8192,
				RecentTurnsKeep:  6,
				EnableDoublePass: false,
				RAGPartitionID:   "anubis_voice",
				BM25K1:           1.4,
				BM25B:            0.75,
				ChunkSizeTokens:  512,
			},
			RouterHints: []string{"anubis", "dis-moi", "salut", "ça va"},
			Thermal: engine.ThermalPolicy{
				PowerProfile:       "silent",
				MaxCPUThreads:      6,
				MaxGPUTempC:        78,
				MaxCPUTempC:        83,
				PrefetchThrottleMs: 25,
			},
		},
	}
}

func (m *Manager) List() []engine.CalibrationPreset {
	m.mu.RLock()
	defer m.mu.RUnlock()
	order := []string{"code_go", "cyber_audit", "deep_reason", "silent_draft", "anubis_voice"}
	out := make([]engine.CalibrationPreset, 0, len(m.presets))
	seen := make(map[string]bool, len(m.presets))
	for _, id := range order {
		if p, ok := m.presets[id]; ok {
			out = append(out, p)
			seen[id] = true
		}
	}
	var custom []engine.CalibrationPreset
	for id, p := range m.presets {
		if !seen[id] {
			custom = append(custom, p)
		}
	}
	sort.Slice(custom, func(i, j int) bool { return custom[i].ID < custom[j].ID })
	out = append(out, custom...)
	return out
}

func (m *Manager) IsBuiltin(id string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.builtins[id]
}

func (m *Manager) Get(id string) (engine.CalibrationPreset, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	p, ok := m.presets[id]
	return p, ok
}

func (m *Manager) Active() engine.CalibrationPreset {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.presets[m.active]
}

func (m *Manager) SetActive(id string) (engine.CalibrationPreset, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.presets[id]
	if !ok {
		return engine.CalibrationPreset{}, fmt.Errorf("presets: profil %q introuvable", id)
	}
	m.active = id
	return p, nil
}

// PresetPatch permet de modifier à chaud le system prompt et les paramètres du preset actif.
type PresetPatch struct {
	SystemPrompt       *string  `json:"system_prompt,omitempty"`
	Temperature        *float32 `json:"temperature,omitempty"`
	TopP               *float32 `json:"top_p,omitempty"`
	TopK               *int     `json:"top_k,omitempty"`
	RepeatPenalty      *float32 `json:"repeat_penalty,omitempty"`
	MaxOutputTokens    *int     `json:"max_output_tokens,omitempty"`
	MaxCPUThreads      *int     `json:"max_cpu_threads,omitempty"`
	MaxContextTokens   *int     `json:"max_context_tokens,omitempty"`
	ExpertVRAMBudgetMB *uint32  `json:"expert_vram_budget_mb,omitempty"`
	PowerProfile       *string  `json:"power_profile,omitempty"`
	MaxGPUTempC        *float64 `json:"max_gpu_temp_c,omitempty"`
	MaxCPUTempC        *float64 `json:"max_cpu_temp_c,omitempty"`
}

func (m *Manager) UpdateActive(patch PresetPatch) (engine.CalibrationPreset, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.presets[m.active]
	if !ok {
		return engine.CalibrationPreset{}, fmt.Errorf("presets: aucun profil actif")
	}
	if patch.SystemPrompt != nil {
		p.SystemPrompt = *patch.SystemPrompt
	}
	if patch.Temperature != nil {
		p.Sampling.Temperature = *patch.Temperature
	}
	if patch.TopP != nil {
		p.Sampling.TopP = *patch.TopP
	}
	if patch.RepeatPenalty != nil {
		p.Sampling.RepeatPenalty = *patch.RepeatPenalty
	}
	if patch.MaxOutputTokens != nil && *patch.MaxOutputTokens > 0 {
		p.Thinking.MaxOutputTokens = *patch.MaxOutputTokens
	}
	if patch.MaxCPUThreads != nil && *patch.MaxCPUThreads > 0 {
		p.Thermal.MaxCPUThreads = *patch.MaxCPUThreads
	}
	if patch.MaxContextTokens != nil && *patch.MaxContextTokens >= 1024 {
		p.Compactor.MaxContextTokens = *patch.MaxContextTokens
		p.MaxKVContextTokens = *patch.MaxContextTokens
	}
	if patch.TopK != nil && *patch.TopK > 0 {
		p.Sampling.TopK = *patch.TopK
	}
	if patch.ExpertVRAMBudgetMB != nil && *patch.ExpertVRAMBudgetMB >= 256 {
		p.ExpertVRAMBudgetMB = *patch.ExpertVRAMBudgetMB
	}
	if patch.PowerProfile != nil && *patch.PowerProfile != "" {
		p.Thermal.PowerProfile = *patch.PowerProfile
	}
	if patch.MaxGPUTempC != nil && *patch.MaxGPUTempC >= 50 {
		p.Thermal.MaxGPUTempC = int(*patch.MaxGPUTempC)
	}
	if patch.MaxCPUTempC != nil && *patch.MaxCPUTempC >= 50 {
		p.Thermal.MaxCPUTempC = int(*patch.MaxCPUTempC)
	}
	m.presets[m.active] = p
	if m.builtins[m.active] {
		m.modified[m.active] = true
	}
	m.saveCustomLocked()
	return p, nil
}

// CustomPresetRequest définit les paramètres pour créer un preset utilisateur.
type CustomPresetRequest struct {
	ID               string  `json:"id"`
	Name             string  `json:"name"`
	Description      string  `json:"description"`
	SystemPrompt     string  `json:"system_prompt"`
	Temperature      float32 `json:"temperature"`
	TopP             float32 `json:"top_p"`
	RepeatPenalty    float32 `json:"repeat_penalty"`
	MaxOutputTokens  int     `json:"max_output_tokens"`
	MaxCPUThreads    int     `json:"max_cpu_threads"`
	MaxContextTokens int     `json:"max_context_tokens"`
	PowerProfile     string  `json:"power_profile"`
}

func sanitizePresetID(raw string) string {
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

func (m *Manager) CreateCustom(req CustomPresetRequest) (engine.CalibrationPreset, error) {
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return engine.CalibrationPreset{}, fmt.Errorf("nom du preset requis")
	}
	id := sanitizePresetID(req.ID)
	if id == "" {
		id = sanitizePresetID(name)
	}
	if id == "" {
		return engine.CalibrationPreset{}, fmt.Errorf("identifiant de preset invalide")
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if m.builtins[id] {
		return engine.CalibrationPreset{}, fmt.Errorf("impossible d'écraser le preset intégré %q", id)
	}
	if req.Temperature < 0 {
		req.Temperature = 0.20
	}
	if req.TopP <= 0 || req.TopP > 1 {
		req.TopP = 0.92
	}
	if req.RepeatPenalty < 1 {
		req.RepeatPenalty = 1.05
	}
	if req.MaxOutputTokens <= 0 {
		req.MaxOutputTokens = 4096
	}
	if req.MaxCPUThreads <= 0 {
		req.MaxCPUThreads = 7
	}
	if req.MaxContextTokens < 1024 {
		req.MaxContextTokens = 12288
	}
	profile := strings.TrimSpace(req.PowerProfile)
	if profile == "" {
		profile = "balanced"
	}
	desc := strings.TrimSpace(req.Description)
	if desc == "" {
		desc = "Preset personnalisé"
	}

	p := engine.CalibrationPreset{
		ID:                 id,
		Name:               name,
		Description:        desc,
		SystemPrompt:       req.SystemPrompt,
		PreheatProfile:     id,
		PinnedExperts:      buildExpertRange(40, 8, 0, 96),
		ActiveExpertsTopK:  2,
		MaxKVContextTokens: req.MaxContextTokens,
		ExpertVRAMBudgetMB: 1400,
		Sampling: engine.SamplingConfig{
			Temperature:   req.Temperature,
			TopP:          req.TopP,
			TopK:          40,
			RepeatPenalty: req.RepeatPenalty,
		},
		ToolsAndGrammar: engine.ToolsAndGrammarConfig{
			AllowedTools: []string{"list_dir", "read_file", "write_file", "grep", "run_command"},
		},
		Thinking: engine.ThinkingPolicy{
			ThinkingBudgetTokens: 1024,
			MaxOutputTokens:      req.MaxOutputTokens,
		},
		Compactor: engine.CompactorPolicy{
			MaxContextTokens: req.MaxContextTokens,
			RecentTurnsKeep:  6,
			EnableDoublePass: true,
			RAGPartitionID:   id,
			BM25K1:           1.5,
			BM25B:            0.75,
			ChunkSizeTokens:  512,
		},
		Thermal: engine.ThermalPolicy{
			PowerProfile:       profile,
			MaxCPUThreads:      req.MaxCPUThreads,
			MaxGPUTempC:        85,
			MaxCPUTempC:        92,
			PrefetchThrottleMs: 10,
		},
	}
	m.presets[id] = p
	m.saveCustomLocked()
	return p, nil
}

func (m *Manager) DeleteCustom(id string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.builtins[id] {
		return "", fmt.Errorf("impossible de supprimer le preset intégré %q", id)
	}
	if _, ok := m.presets[id]; !ok {
		return "", fmt.Errorf("preset %q introuvable", id)
	}
	delete(m.presets, id)
	if m.active == id {
		m.active = "code_go"
	}
	m.saveCustomLocked()
	return m.active, nil
}

// ResolveFreeTextExperts détermine une liste d'experts MoE à préchauffer à partir d'un texte libre
// (utilisé par POST /v1/experts/preheat en mode free_text).
func (m *Manager) ResolveFreeTextExperts(text string) ([]uint32, string) {
	lower := strings.ToLower(text)
	m.mu.RLock()
	defer m.mu.RUnlock()

	for _, p := range m.presets {
		for _, hint := range p.RouterHints {
			if strings.Contains(lower, hint) {
				return p.PinnedExperts, p.ID
			}
		}
	}
	// Hachage léger vers un sous-ensemble d'experts si aucun hint ne correspond
	var sum uint32
	for i := 0; i < len(lower); i++ {
		sum = sum*31 + uint32(lower[i])
	}
	return buildExpertRange(40, 8, sum%8, 64), "free_text_dynamic"
}
