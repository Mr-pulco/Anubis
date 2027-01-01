package telemetry

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// LogHub duplique les logs lisibles humainement vers stdout, un fichier .log persistant
// et un ring-buffer mémoire exposé sur GET /v1/logs.
type LogHub struct {
	mu      sync.Mutex
	file    *os.File
	filePath string
	lines   []string
	max     int
	out     io.Writer
}

func NewLogHub(logPath string, maxLines int) (*LogHub, error) {
	enableConsoleANSI()
	if maxLines <= 0 {
		maxLines = 200
	}
	h := &LogHub{
		lines:    make([]string, 0, maxLines),
		max:      maxLines,
		out:      os.Stdout,
		filePath: logPath,
	}
	if logPath != "" {
		if err := os.MkdirAll(filepath.Dir(logPath), 0o755); err != nil {
			return nil, err
		}
		f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		if err != nil {
			return nil, err
		}
		h.file = f
	}
	return h, nil
}

func (h *LogHub) Write(p []byte) (int, error) {
	h.mu.Lock()
	defer h.mu.Unlock()

	if h.out != nil {
		_, _ = h.out.Write([]byte(colorizeConsoleLog(string(p))))
	}
	if h.file != nil {
		_, _ = h.file.Write(p)
	}

	text := strings.ReplaceAll(string(p), "\r\n", "\n")
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimRight(line, " \t")
		if line == "" {
			continue
		}
		if len(h.lines) >= h.max {
			h.lines = append(h.lines[1:], line)
		} else {
			h.lines = append(h.lines, line)
		}
	}
	return len(p), nil
}

func (h *LogHub) RecentLines() []string {
	if h == nil {
		return nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]string, len(h.lines))
	copy(out, h.lines)
	return out
}

func (h *LogHub) FilePath() string {
	if h == nil {
		return ""
	}
	return h.filePath
}

func (h *LogHub) Close() {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.file != nil {
		_ = h.file.Close()
		h.file = nil
	}
}

func colorizeConsoleLog(s string) string {
	const (
		reset   = "\x1b[0m"
		dim     = "\x1b[90m"
		red     = "\x1b[31m"
		green   = "\x1b[32m"
		yellow  = "\x1b[33m"
		blue    = "\x1b[34m"
		magenta = "\x1b[35m"
		cyan    = "\x1b[36m"
		gold    = "\x1b[38;5;220m"
	)
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		if line == "" {
			continue
		}
		// Timestamp Go standard "YYYY/MM/DD HH:MM:SS " (20 chars)
		prefix := ""
		rest := line
		if len(line) > 20 && line[4] == '/' && line[7] == '/' && line[10] == ' ' && line[13] == ':' && line[16] == ':' {
			prefix = dim + line[:19] + reset + " "
			rest = line[20:]
		}
		repl := []struct{ tag, col string }{
			{"[Anubis]", gold},
			{"[Passeur]", cyan},
			{"[Sillage]", magenta},
			{"[Preset]", blue},
			{"[AutoCalibrate]", green},
			{"[DirectIO]", yellow},
			{"[Reclaimer]", dim},
			{"[Provider]", cyan},
			{"[Boot]", green},
			{"[Companion]", magenta},
			{"[Embaumement]", blue},
			{"[Chat]", gold},
			{"[Perf]", green},
			{"[SSE]", green},
			{"[REQ]", cyan},
			{"[TTFT]", gold},
			{"[OK]", green},
			{"[STOP]", yellow},
			{"[RETRY]", yellow},
			{"[ERR]", red},
		}
		for _, r := range repl {
			if strings.Contains(rest, r.tag) {
				rest = strings.ReplaceAll(rest, r.tag, r.col+r.tag+reset)
			}
		}
		low := strings.ToLower(rest)
		if strings.Contains(low, "erreur") || strings.Contains(low, "échec") || strings.Contains(low, "error") || strings.Contains(low, "failed") {
			rest = red + rest + reset
		}
		lines[i] = prefix + rest
	}
	return strings.Join(lines, "\n")
}
