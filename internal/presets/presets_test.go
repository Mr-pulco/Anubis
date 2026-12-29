package presets

import (
	"testing"

	"anubis/internal/engine"
)

func TestPruneToolsAndMatchRouterHint(t *testing.T) {
	tools := []OpenAITool{
		{Type: "function", Function: OpenAIFunction{Name: "read_file"}},
		{Type: "function", Function: OpenAIFunction{Name: "drop_database"}},
		{Type: "function", Function: OpenAIFunction{Name: "grep"}},
	}
	pruned := PruneTools(tools, engine.ToolsAndGrammarConfig{
		AllowedTools: []string{"read_file", "grep"},
	})
	if len(pruned) != 2 {
		t.Fatalf("attendu 2 outils autorisés, obtenu %d", len(pruned))
	}

	m := NewManager()
	id, ok := m.MatchRouterHint("Analyse ce pcap wireshark avec cve-2025")
	if !ok || id != "cyber_audit" {
		t.Fatalf("MatchRouterHint attendu cyber_audit, obtenu %q (ok=%v)", id, ok)
	}
}
