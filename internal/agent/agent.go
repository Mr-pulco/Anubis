package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// ToolCall représente un appel d'outil émis par le modèle (<tool_call>...</tool_call>).
type ToolCall struct {
	Name      string         `json:"name"`
	Arguments map[string]any `json:"arguments"`
}

// Config configure le bac à sable de l'agent autonome Anubis.
type Config struct {
	WorkDir   string
	AllowExec bool
	MaxSteps  int
}

// Runner exécute les outils locaux demandés par le modèle en respectant le workspace et le preset.
type Runner struct {
	cfg Config
}

func NewRunner(cfg Config) *Runner {
	if cfg.WorkDir == "" {
		cfg.WorkDir, _ = os.Getwd()
	}
	abs, err := filepath.Abs(cfg.WorkDir)
	if err == nil {
		cfg.WorkDir = abs
	}
	if cfg.MaxSteps <= 0 {
		cfg.MaxSteps = 8
	}
	return &Runner{cfg: cfg}
}

func (r *Runner) MaxSteps() int {
	return r.cfg.MaxSteps
}

// SystemInstructions retourne les instructions d'outils injectées au modèle en mode Agent.
func (r *Runner) SystemInstructions(allowedTools []string) string {
	all := []string{"list_dir", "read_file", "grep", "write_file"}
	if r.cfg.AllowExec {
		all = append(all, "run_command")
	}

	active := all
	if len(allowedTools) > 0 {
		allowMap := make(map[string]bool, len(allowedTools))
		for _, t := range allowedTools {
			allowMap[strings.ToLower(strings.TrimSpace(t))] = true
		}
		var filtered []string
		for _, t := range all {
			if allowMap[t] {
				filtered = append(filtered, t)
			}
		}
		if len(filtered) > 0 {
			active = filtered
		}
	}

	var b strings.Builder
	b.WriteString("\n\n[MODE AGENT ANUBIS]\n")
	b.WriteString("Workspace: " + r.cfg.WorkDir + "\n")
	b.WriteString("Tu peux agir directement avec des outils. Pour appeler un outil, écris EXACTEMENT:\n")
	b.WriteString("<tool_call>{\"name\":\"NOM_OUTIL\",\"arguments\":{...}}</tool_call>\n")
	b.WriteString("Outils autorisés: " + strings.Join(active, ", ") + ".\n")
	b.WriteString("- list_dir: {\"path\":\".\"}\n")
	b.WriteString("- read_file: {\"path\":\"fichier.go\", \"start_line\":1, \"end_line\":120}\n")
	b.WriteString("- grep: {\"pattern\":\"mot\", \"path\":\".\"}\n")
	b.WriteString("- write_file: {\"path\":\"fichier.txt\", \"content\":\"...\"}\n")
	if r.cfg.AllowExec {
		b.WriteString("- run_command: {\"command\":\"go test ./...\"}\n")
	}
	b.WriteString("Attends <tool_response> avant de conclure. Si aucun outil n'est nécessaire, réponds directement.")
	return b.String()
}

var (
	toolCallRe  = regexp.MustCompile(`(?s)<tool_call>\s*(\{.*?\})\s*</tool_call>`)
	qwenFuncRe  = regexp.MustCompile(`(?s)<function=([A-Za-z0-9_]+)>\s*(.*?)\s*</function>`)
	qwenParamRe = regexp.MustCompile(`(?s)<parameter=([A-Za-z0-9_]+)>\s*(.*?)\s*</parameter>`)
	bareJSONRe  = regexp.MustCompile(`(?s)\{\s*"name"\s*:\s*"[^"]+"\s*,\s*"arguments"\s*:\s*\{.*?\}\s*\}`)
)

// ExtractToolCalls extrait les appels JSON (<tool_call>{...}</tool_call>),
// le format natif Qwen4 (<function=name><parameter=k>v</parameter></function>),
// et le JSON nu {"name":"...","arguments":{...}} (quand special=false filtre <tool_call>).
func ExtractToolCalls(text string) []ToolCall {
	var calls []ToolCall
	for _, m := range toolCallRe.FindAllStringSubmatch(text, -1) {
		var tc ToolCall
		if err := json.Unmarshal([]byte(m[1]), &tc); err == nil && tc.Name != "" {
			calls = append(calls, tc)
		}
	}
	if len(calls) > 0 {
		return calls
	}
	for _, fm := range qwenFuncRe.FindAllStringSubmatch(text, -1) {
		args := make(map[string]any)
		for _, pm := range qwenParamRe.FindAllStringSubmatch(fm[2], -1) {
			args[strings.TrimSpace(pm[1])] = strings.TrimSpace(pm[2])
		}
		calls = append(calls, ToolCall{
			Name:      strings.TrimSpace(fm[1]),
			Arguments: args,
		})
	}
	if len(calls) > 0 {
		return calls
	}
	for _, raw := range bareJSONRe.FindAllString(text, -1) {
		var tc ToolCall
		if err := json.Unmarshal([]byte(raw), &tc); err == nil && tc.Name != "" {
			calls = append(calls, tc)
		}
	}
	return calls
}

func (r *Runner) resolveReadPath(rel string) (string, error) {
	if rel == "" {
		rel = "."
	}
	var target string
	if filepath.IsAbs(rel) {
		target = filepath.Clean(rel)
	} else {
		target = filepath.Clean(filepath.Join(r.cfg.WorkDir, rel))
	}
	if relCheck, err := filepath.Rel(r.cfg.WorkDir, target); err == nil && !strings.HasPrefix(relCheck, "..") {
		return target, nil
	}
	if home, err := os.UserHomeDir(); err == nil {
		if relHome, hErr := filepath.Rel(home, target); hErr == nil && !strings.HasPrefix(relHome, "..") {
			return target, nil
		}
	}
	return "", fmt.Errorf("accès lecture refusé (%s)", rel)
}

func (r *Runner) resolveSafePath(rel string) (string, error) {
	if rel == "" {
		rel = "."
	}
	var target string
	if filepath.IsAbs(rel) {
		target = filepath.Clean(rel)
	} else {
		target = filepath.Clean(filepath.Join(r.cfg.WorkDir, rel))
	}
	relCheck, err := filepath.Rel(r.cfg.WorkDir, target)
	if err != nil || strings.HasPrefix(relCheck, "..") {
		return "", fmt.Errorf("accès refusé hors du workspace (%s)", rel)
	}
	return target, nil
}

func argStr(args map[string]any, key string) string {
	if v, ok := args[key]; ok {
		if s, ok := v.(string); ok {
			return s
		}
	}
	return ""
}

func argInt(args map[string]any, key string, def int) int {
	if v, ok := args[key]; ok {
		if f, ok := v.(float64); ok {
			return int(f)
		}
	}
	return def
}

// Execute exécute un ToolCall en vérifiant les droits du preset et retourne le résultat texte borné.
func (r *Runner) Execute(ctx context.Context, tc ToolCall, allowedTools []string) string {
	name := strings.ToLower(strings.TrimSpace(tc.Name))
	if len(allowedTools) > 0 {
		ok := false
		for _, a := range allowedTools {
			if strings.EqualFold(strings.TrimSpace(a), name) {
				ok = true
				break
			}
		}
		if !ok {
			return fmt.Sprintf("Erreur: outil %q non autorisé par le preset actif", name)
		}
	}

	switch name {
	case "list_dir":
		p, err := r.resolveReadPath(argStr(tc.Arguments, "path"))
		if err != nil {
			return "Erreur: " + err.Error()
		}
		entries, err := os.ReadDir(p)
		if err != nil {
			return "Erreur: " + err.Error()
		}
		var out []string
		for i, e := range entries {
			if i >= 100 {
				out = append(out, "... (tronqué à 100 entrées)")
				break
			}
			suffix := ""
			if e.IsDir() {
				suffix = "/"
			}
			out = append(out, e.Name()+suffix)
		}
		return strings.Join(out, "\n")

	case "read_file":
		p, err := r.resolveReadPath(argStr(tc.Arguments, "path"))
		if err != nil {
			return "Erreur: " + err.Error()
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return "Erreur: " + err.Error()
		}
		lines := strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n")
		start := argInt(tc.Arguments, "start_line", 1)
		end := argInt(tc.Arguments, "end_line", start+120)
		if start < 1 {
			start = 1
		}
		if end > len(lines) {
			end = len(lines)
		}
		if start > len(lines) {
			return "(fin de fichier atteinte)"
		}
		var out strings.Builder
		for i := start - 1; i < end; i++ {
			fmt.Fprintf(&out, "%d: %s\n", i+1, lines[i])
			if out.Len() > 12000 {
				out.WriteString("... (tronqué à 12 Ko)\n")
				break
			}
		}
		return out.String()

	case "write_file":
		p, err := r.resolveSafePath(argStr(tc.Arguments, "path"))
		if err != nil {
			return "Erreur: " + err.Error()
		}
		content := argStr(tc.Arguments, "content")
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return "Erreur: " + err.Error()
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			return "Erreur: " + err.Error()
		}
		return fmt.Sprintf("OK: écrit %d octets dans %s", len(content), p)

	case "grep":
		pat := argStr(tc.Arguments, "pattern")
		if pat == "" {
			return "Erreur: pattern vide"
		}
		root, err := r.resolveReadPath(argStr(tc.Arguments, "path"))
		if err != nil {
			return "Erreur: " + err.Error()
		}
		lowerPat := strings.ToLower(pat)
		var hits []string
		_ = filepath.WalkDir(root, func(path string, d os.DirEntry, wErr error) error {
			if wErr != nil || len(hits) >= 40 {
				return filepath.SkipDir
			}
			if d.IsDir() {
				base := d.Name()
				if base == ".git" || base == ".anubis_data" || base == "node_modules" {
					return filepath.SkipDir
				}
				return nil
			}
			info, err := d.Info()
			if err != nil || info.Size() > 512*1024 {
				return nil
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return nil
			}
			rel, _ := filepath.Rel(r.cfg.WorkDir, path)
			for idx, line := range strings.Split(string(data), "\n") {
				if strings.Contains(strings.ToLower(line), lowerPat) {
					hits = append(hits, fmt.Sprintf("%s:%d: %s", rel, idx+1, strings.TrimSpace(line)))
					if len(hits) >= 40 {
						break
					}
				}
			}
			return nil
		})
		if len(hits) == 0 {
			return "(aucune correspondance)"
		}
		return strings.Join(hits, "\n")

	case "run_command":
		if !r.cfg.AllowExec {
			return "Erreur: run_command désactivé (lancer avec --agent-allow-exec)"
		}
		cmdText := argStr(tc.Arguments, "command")
		if cmdText == "" {
			return "Erreur: command vide"
		}
		cCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		cmd := exec.CommandContext(cCtx, "powershell", "-NoProfile", "-NonInteractive", "-Command", cmdText)
		cmd.Dir = r.cfg.WorkDir
		var buf bytes.Buffer
		cmd.Stdout = &buf
		cmd.Stderr = &buf
		err := cmd.Run()
		out := buf.String()
		if len(out) > 8192 {
			out = out[:8192] + "\n... (tronqué à 8 Ko)"
		}
		if err != nil {
			return fmt.Sprintf("Erreur (%v):\n%s", err, out)
		}
		if strings.TrimSpace(out) == "" {
			return "OK (sortie vide)"
		}
		return out

	default:
		return fmt.Sprintf("Erreur: outil inconnu %q", name)
	}
}
