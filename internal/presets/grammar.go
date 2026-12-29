package presets

import (
	"os"
	"strings"

	"anubis/internal/engine"
)

// OpenAITool représente une définition d'outil OpenAI-compat dans /v1/chat/completions.
type OpenAITool struct {
	Type     string         `json:"type"`
	Function OpenAIFunction `json:"function"`
}

type OpenAIFunction struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Parameters  any    `json:"parameters,omitempty"`
}

// PruneTools filtre les outils entrants selon ToolsAndGrammar.AllowedTools du preset actif (Section 6).
func PruneTools(tools []OpenAITool, cfg engine.ToolsAndGrammarConfig) []OpenAITool {
	if len(tools) == 0 || len(cfg.AllowedTools) == 0 {
		return tools
	}
	allowed := make(map[string]struct{}, len(cfg.AllowedTools))
	for _, name := range cfg.AllowedTools {
		allowed[strings.ToLower(strings.TrimSpace(name))] = struct{}{}
	}
	out := make([]OpenAITool, 0, len(tools))
	for _, t := range tools {
		if _, ok := allowed[strings.ToLower(t.Function.Name)]; ok {
			out = append(out, t)
		}
	}
	return out
}

// LoadGrammar lit une grammaire GBNF depuis GrammarPath si configurée.
func LoadGrammar(cfg engine.ToolsAndGrammarConfig) (string, error) {
	if cfg.GrammarPath == "" {
		return "", nil
	}
	b, err := os.ReadFile(cfg.GrammarPath)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// MatchRouterHint détecte le CalibrationPreset le plus pertinent pour un prompt donné (Section 6 Auto-bascule).
func (m *Manager) MatchRouterHint(prompt string) (string, bool) {
	lower := strings.ToLower(prompt)
	m.mu.RLock()
	defer m.mu.RUnlock()

	bestID := ""
	bestScore := 0
	for id, p := range m.presets {
		score := 0
		for _, hint := range p.RouterHints {
			if strings.Contains(lower, strings.ToLower(hint)) {
				score++
			}
		}
		if score > bestScore {
			bestScore = score
			bestID = id
		}
	}
	return bestID, bestScore > 0
}
