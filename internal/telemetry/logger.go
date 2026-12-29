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
		_, _ = h.out.Write(p)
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
