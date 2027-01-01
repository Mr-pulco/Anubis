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
	"sync"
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

// PendingApproval représente une action en attente d'autorisation utilisateur.
type PendingApproval struct {
	ID      string `json:"id"`
	Tool    string `json:"tool"`
	Summary string `json:"summary"`
	Diff    string `json:"diff,omitempty"`
	ch      chan bool
}

// Runner exécute les outils locaux demandés par le modèle en respectant le workspace et le preset.
type Runner struct {
	cfg     Config
	mu      sync.Mutex
	pending map[string]*PendingApproval
	seq     int64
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
	return &Runner{
		cfg:     cfg,
		pending: make(map[string]*PendingApproval),
	}
}

func (r *Runner) MaxSteps() int {
	return r.cfg.MaxSteps
}

func (r *Runner) AllowExec() bool {
	return r.cfg.AllowExec
}

func (r *Runner) WorkDir() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cfg.WorkDir
}

func (r *Runner) SetWorkDir(dir string) error {
	abs, err := filepath.Abs(strings.TrimSpace(dir))
	if err != nil {
		return err
	}
	st, err := os.Stat(abs)
	if err != nil || !st.IsDir() {
		return fmt.Errorf("répertoire invalide: %s", abs)
	}
	r.mu.Lock()
	r.cfg.WorkDir = abs
	r.mu.Unlock()
	return nil
}

// NeedsApproval indique si un appel d'outil nécessite l'autorisation explicite de l'utilisateur.
func (r *Runner) NeedsApproval(tc ToolCall) bool {
	name := strings.ToLower(strings.TrimSpace(tc.Name))
	if name == "git_status" || name == "git_diff" {
		return false
	}
	if name == "write_file" || name == "run_command" {
		return true
	}
	if name == "list_dir" || name == "read_file" || name == "grep" {
		_, err := r.resolveReadPath(argStr(tc.Arguments, "path"))
		return err != nil
	}
	return true
}

func buildWriteDiff(oldText, newText string) string {
	oldLines := strings.Split(strings.ReplaceAll(oldText, "\r\n", "\n"), "\n")
	newLines := strings.Split(strings.ReplaceAll(newText, "\r\n", "\n"), "\n")
	if oldText == "" {
		var b strings.Builder
		b.WriteString("+++ nouveau fichier\n")
		for i, l := range newLines {
			if i >= 40 {
				fmt.Fprintf(&b, "... (+%d lignes)\n", len(newLines)-i)
				break
			}
			b.WriteString("+ " + l + "\n")
		}
		return b.String()
	}
	oldSet := make(map[string]int, len(oldLines))
	for _, l := range oldLines {
		oldSet[l]++
	}
	newSet := make(map[string]int, len(newLines))
	for _, l := range newLines {
		newSet[l]++
	}
	var b strings.Builder
	shown := 0
	for _, l := range oldLines {
		if newSet[l] == 0 {
			b.WriteString("- " + l + "\n")
			shown++
		} else {
			newSet[l]--
		}
		if shown >= 35 {
			break
		}
	}
	for _, l := range newLines {
		if oldSet[l] == 0 {
			b.WriteString("+ " + l + "\n")
			shown++
		} else {
			oldSet[l]--
		}
		if shown >= 70 {
			b.WriteString("... (diff tronqué)\n")
			break
		}
	}
	if shown == 0 {
		return "(aucun changement de ligne)"
	}
	return b.String()
}

// RequestApproval met l'action en attente et bloque jusqu'à décision de l'utilisateur (ou timeout/annulation).
func (r *Runner) RequestApproval(ctx context.Context, tc ToolCall) bool {
	summary := tc.Name
	diffStr := ""
	switch strings.ToLower(strings.TrimSpace(tc.Name)) {
	case "run_command":
		summary = "Exécuter commande : " + argStr(tc.Arguments, "command")
	case "write_file":
		rel := argStr(tc.Arguments, "path")
		summary = "Écrire fichier : " + rel
		targetPath := rel
		if !filepath.IsAbs(targetPath) {
			targetPath = filepath.Join(r.WorkDir(), rel)
		}
		oldBytes, _ := os.ReadFile(filepath.Clean(targetPath))
		diffStr = buildWriteDiff(string(oldBytes), argStr(tc.Arguments, "content"))
	default:
		b, _ := json.Marshal(tc.Arguments)
		summary = tc.Name + " " + string(b)
	}

	r.mu.Lock()
	r.seq++
	id := fmt.Sprintf("apr-%d-%d", time.Now().UnixNano(), r.seq)
	pa := &PendingApproval{
		ID:      id,
		Tool:    tc.Name,
		Summary: summary,
		Diff:    diffStr,
		ch:      make(chan bool, 1),
	}
	r.pending[id] = pa
	r.mu.Unlock()

	defer func() {
		r.mu.Lock()
		delete(r.pending, id)
		r.mu.Unlock()
	}()

	select {
	case allow := <-pa.ch:
		return allow
	case <-ctx.Done():
		return false
	case <-time.After(60 * time.Second):
		return false
	}
}

// ResolveApproval débloque une action en attente.
func (r *Runner) ResolveApproval(id string, allow bool) bool {
	r.mu.Lock()
	pa, ok := r.pending[id]
	if ok {
		delete(r.pending, id)
	}
	r.mu.Unlock()
	if !ok {
		return false
	}
	select {
	case pa.ch <- allow:
	default:
	}
	return true
}

// ListPending retourne les actions en attente d'autorisation.
func (r *Runner) ListPending() []PendingApproval {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]PendingApproval, 0, len(r.pending))
	for _, p := range r.pending {
		out = append(out, PendingApproval{ID: p.ID, Tool: p.Tool, Summary: p.Summary, Diff: p.Diff})
	}
	return out
}

// SystemInstructions retourne les instructions d'outils injectées au modèle en mode Agent.
func (r *Runner) SystemInstructions(allowedTools []string) string {
	return r.SystemInstructionsWithExec(allowedTools, r.cfg.AllowExec)
}

func activeTools(allowedTools []string, allowExec bool) []string {
	all := []string{"list_dir", "read_file", "grep", "write_file", "git_status", "git_diff"}
	if allowExec {
		all = append(all, "run_command")
	}
	if len(allowedTools) == 0 {
		return all
	}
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
		return filtered
	}
	return all
}

// OpenAITools retourne la liste des outils au format function calling OpenAI-compat.
func (r *Runner) OpenAITools(allowedTools []string, allowExec bool) []map[string]any {
	active := activeTools(allowedTools, allowExec)
	defs := map[string]map[string]any{
		"list_dir": {
			"type": "function",
			"function": map[string]any{
				"name":        "list_dir",
				"description": "Liste les fichiers et dossiers d'un répertoire du workspace.",
				"parameters": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"path": map[string]any{"type": "string", "description": "Chemin relatif (ex: .)"},
					},
				},
			},
		},
		"read_file": {
			"type": "function",
			"function": map[string]any{
				"name":        "read_file",
				"description": "Lit le contenu d'un fichier texte.",
				"parameters": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"path":       map[string]any{"type": "string", "description": "Chemin du fichier"},
						"start_line": map[string]any{"type": "integer"},
						"end_line":   map[string]any{"type": "integer"},
					},
					"required": []string{"path"},
				},
			},
		},
		"grep": {
			"type": "function",
			"function": map[string]any{
				"name":        "grep",
				"description": "Recherche un motif texte dans les fichiers du workspace.",
				"parameters": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"pattern": map[string]any{"type": "string", "description": "Motif à rechercher"},
						"path":    map[string]any{"type": "string", "description": "Sous-dossier optionnel"},
					},
					"required": []string{"pattern"},
				},
			},
		},
		"write_file": {
			"type": "function",
			"function": map[string]any{
				"name":        "write_file",
				"description": "Crée ou écrit un fichier dans le workspace.",
				"parameters": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"path":    map[string]any{"type": "string"},
						"content": map[string]any{"type": "string"},
					},
					"required": []string{"path", "content"},
				},
			},
		},
		"run_command": {
			"type": "function",
			"function": map[string]any{
				"name":        "run_command",
				"description": "Exécute une commande shell PowerShell dans le workspace.",
				"parameters": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"command": map[string]any{"type": "string"},
					},
					"required": []string{"command"},
				},
			},
		},
		"git_status": {
			"type": "function",
			"function": map[string]any{
				"name":        "git_status",
				"description": "Affiche le statut git courant (git status --short -b) du workspace.",
				"parameters": map[string]any{
					"type":       "object",
					"properties": map[string]any{},
				},
			},
		},
		"git_diff": {
			"type": "function",
			"function": map[string]any{
				"name":        "git_diff",
				"description": "Affiche le diff git (git diff) du workspace ou d'un fichier.",
				"parameters": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"path": map[string]any{"type": "string", "description": "Chemin relatif optionnel"},
					},
				},
			},
		},
	}
	out := make([]map[string]any, 0, len(active))
	for _, name := range active {
		if d, ok := defs[name]; ok {
			out = append(out, d)
		}
	}
	return out
}

// SystemInstructionsWithExec permet d'activer run_command en mode approbation interactive.
func (r *Runner) SystemInstructionsWithExec(allowedTools []string, allowExec bool) string {
	active := activeTools(allowedTools, allowExec)

	var b strings.Builder
	b.WriteString("\n\n[MODE AGENT ANUBIS]\n")
	b.WriteString("Workspace: " + r.cfg.WorkDir + "\n")
	b.WriteString("Pour une simple discussion ou question sans action sur un fichier/PC, N'UTILISE PAS d'outil et réponds directement.\n")
	b.WriteString("Si et seulement si une action réelle sur le PC est demandée, écris UNIQUEMENT du JSON strict valide :\n")
	b.WriteString("<tool_call>{\"name\":\"NOM_OUTIL\",\"arguments\":{...}}</tool_call>\n")
	b.WriteString("Outils autorisés: " + strings.Join(active, ", ") + ".\n")
	b.WriteString("- list_dir: {\"path\":\".\"}\n")
	b.WriteString("- read_file: {\"path\":\"fichier.go\", \"start_line\":1, \"end_line\":120}\n")
	b.WriteString("- grep: {\"pattern\":\"mot\", \"path\":\".\"}\n")
	b.WriteString("- write_file: {\"path\":\"fichier.txt\", \"content\":\"...\"}\n")
	b.WriteString("- git_status: {}\n")
	b.WriteString("- git_diff: {\"path\":\"\"}\n")
	if allowExec {
		b.WriteString("- run_command: {\"command\":\"New-Item -ItemType Directory -Path ...\"}\n")
	}
	b.WriteString("Arrête-toi après </tool_call>. N'écris JAMAIS <tool_response> toi-même et n'invente jamais qu'une action est faite sans réponse réelle.")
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

// Execute exécute un ToolCall en respectant le sandbox workspace.
func (r *Runner) Execute(ctx context.Context, tc ToolCall, allowedTools []string) string {
	return r.ExecuteApproved(ctx, tc, allowedTools, false)
}

// ExecuteApproved exécute un ToolCall ; si approved == true (accord explicite utilisateur),
// lève les restrictions de chemin/commande.
func (r *Runner) ExecuteApproved(ctx context.Context, tc ToolCall, allowedTools []string, approved bool) string {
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
		var p string
		var err error
		if approved {
			p = filepath.Clean(argStr(tc.Arguments, "path"))
			if p == "" || p == "." {
				p = r.cfg.WorkDir
			}
		} else {
			p, err = r.resolveReadPath(argStr(tc.Arguments, "path"))
		}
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
		var p string
		var err error
		if approved {
			p = filepath.Clean(argStr(tc.Arguments, "path"))
		} else {
			p, err = r.resolveReadPath(argStr(tc.Arguments, "path"))
		}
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
		var p string
		var err error
		if approved {
			rawP := argStr(tc.Arguments, "path")
			if filepath.IsAbs(rawP) {
				p = filepath.Clean(rawP)
			} else {
				p = filepath.Clean(filepath.Join(r.cfg.WorkDir, rawP))
			}
		} else {
			p, err = r.resolveSafePath(argStr(tc.Arguments, "path"))
		}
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

	case "git_status":
		cctx, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		cmd := exec.CommandContext(cctx, "git", "status", "--short", "-b")
		cmd.Dir = r.WorkDir()
		out, err := cmd.CombinedOutput()
		if err != nil && len(out) == 0 {
			return "Erreur git_status: " + err.Error()
		}
		if len(out) == 0 {
			return "(working tree clean)"
		}
		return string(out)

	case "git_diff":
		cctx, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		args := []string{"diff"}
		if rel := strings.TrimSpace(argStr(tc.Arguments, "path")); rel != "" {
			args = append(args, "--", rel)
		}
		cmd := exec.CommandContext(cctx, "git", args...)
		cmd.Dir = r.WorkDir()
		out, err := cmd.CombinedOutput()
		if err != nil && len(out) == 0 {
			return "Erreur git_diff: " + err.Error()
		}
		s := string(out)
		if s == "" {
			return "(aucun diff)"
		}
		if len(s) > 12000 {
			return s[:12000] + "\n... (diff tronqué à 12 Ko)"
		}
		return s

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
		if !r.cfg.AllowExec && !approved {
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
