package agent

import (
	"context"
	"strings"
	"testing"
)

func TestAgentToolsAndExtraction(t *testing.T) {
	dir := t.TempDir()
	r := NewRunner(Config{WorkDir: dir, AllowExec: false})

	txt := `Je vais écrire un fichier.
<tool_call>{"name":"write_file","arguments":{"path":"hello.txt","content":"bonjour anubis"}}</tool_call>`

	calls := ExtractToolCalls(txt)
	if len(calls) != 1 || calls[0].Name != "write_file" {
		t.Fatalf("ExtractToolCalls échoué: %+v", calls)
	}

	res := r.Execute(context.Background(), calls[0], []string{"write_file", "read_file", "list_dir", "grep"})
	if !strings.HasPrefix(res, "OK:") {
		t.Fatalf("write_file échoué: %s", res)
	}

	readRes := r.Execute(context.Background(), ToolCall{
		Name:      "read_file",
		Arguments: map[string]any{"path": "hello.txt"},
	}, nil)
	if !strings.Contains(readRes, "bonjour anubis") {
		t.Fatalf("read_file inattendu: %s", readRes)
	}

	// Sécurité hors workspace
	escRes := r.Execute(context.Background(), ToolCall{
		Name:      "read_file",
		Arguments: map[string]any{"path": "../secret.txt"},
	}, nil)
	if !strings.Contains(escRes, "refusé") {
		t.Fatalf("traversée de répertoire non bloquée: %s", escRes)
	}
}
