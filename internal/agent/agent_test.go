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

	// Format natif Qwen4 (<function=...><parameter=...>)
	qwenTxt := "<function=list_dir>\n<parameter=path>\n" + dir + "\n</parameter>\n</function>"
	qCalls := ExtractToolCalls(qwenTxt)
	if len(qCalls) != 1 || qCalls[0].Name != "list_dir" || qCalls[0].Arguments["path"] != dir {
		t.Fatalf("ExtractToolCalls Qwen4 échoué: %+v", qCalls)
	}

	// Format JSON nu (quand <tool_call> est filtré par special=false)
	bare := `{"name":"list_dir","arguments":{"path":"C:\\Users\\Horus\\Desktop"}}`
	bCalls := ExtractToolCalls(bare)
	if len(bCalls) != 1 || bCalls[0].Name != "list_dir" {
		t.Fatalf("ExtractToolCalls bare JSON échoué: %+v", bCalls)
	}

	// Sécurité écriture hors workspace
	escRes := r.Execute(context.Background(), ToolCall{
		Name:      "write_file",
		Arguments: map[string]any{"path": "../secret.txt", "content": "x"},
	}, nil)
	if !strings.Contains(escRes, "refusé") {
		t.Fatalf("traversée de répertoire non bloquée: %s", escRes)
	}
}
