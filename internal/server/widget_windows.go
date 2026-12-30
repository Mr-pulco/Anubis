//go:build windows

package server

import (
	"os"
	"os/exec"
	"path/filepath"
	"sync"

	"anubis/ui"
)

type widgetProc struct {
	mu  sync.Mutex
	cmd *exec.Cmd
}

func newWidgetProc() *widgetProc {
	return &widgetProc{}
}

func (w *widgetProc) Launch(baseURL string) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	if w.cmd != nil && w.cmd.Process != nil && w.cmd.ProcessState == nil {
		_ = w.cmd.Process.Kill()
		_, _ = w.cmd.Process.Wait()
	}

	scriptPath := filepath.Join(os.TempDir(), "anubis_widget.ps1")
	data := ui.WidgetPS1
	if len(data) < 3 || data[0] != 0xEF || data[1] != 0xBB || data[2] != 0xBF {
		data = append([]byte{0xEF, 0xBB, 0xBF}, data...)
	}
	if err := os.WriteFile(scriptPath, data, 0600); err != nil {
		return err
	}

	cmd := exec.Command(
		"powershell",
		"-NoProfile",
		"-STA",
		"-WindowStyle", "Hidden",
		"-ExecutionPolicy", "Bypass",
		"-File", scriptPath,
		"-BaseUrl", baseURL,
	)
	if err := cmd.Start(); err != nil {
		return err
	}
	w.cmd = cmd
	go func(c *exec.Cmd) { _ = c.Wait() }(cmd)
	return nil
}

func (w *widgetProc) Close() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.cmd != nil && w.cmd.Process != nil && w.cmd.ProcessState == nil {
		_ = w.cmd.Process.Kill()
	}
	w.cmd = nil
}
