package passeur

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"anubis/internal/engine"
)

// Sidecar pilote un processus llama-server.exe local en arrière-plan pour bénéficier
// du décodage spéculatif natif draft-mtp + ngram-mod (30+ tok/s sur Qwen4-35B-A3B)
// tout en conservant La Balance, les Presets, le Reclaimer, l'UI et la télémétrie d'Anubis.
type Sidecar struct {
	cmd     *exec.Cmd
	baseURL string
	client  *http.Client
}

func StartSidecar(binPath, modelPath string, ctxSize, threads uint32) (*Sidecar, error) {
	if _, err := os.Stat(binPath); err != nil {
		return nil, fmt.Errorf("sidecar introuvable (%s): %w", binPath, err)
	}
	if ctxSize == 0 {
		ctxSize = 12288
	}
	if threads == 0 {
		threads = 7
	}

	port := 18081
	args := []string{
		"-m", modelPath,
		"-c", fmt.Sprintf("%d", ctxSize),
		"-np", "1",
		"-cmoe",
		"--load-mode", "none",
		"-ctk", "q8_0",
		"-ctv", "q8_0",
		"-fa", "on",
		"--threads", fmt.Sprintf("%d", threads),
		"--threads-batch", "12",
		"--prio", "2",
		"--prio-batch", "2",
		"--ctx-checkpoints", "0",
		"--spec-type", "draft-mtp,ngram-mod",
		"--spec-draft-n-max", "2",
		"--reasoning-budget", "0",
		"--no-reasoning-preserve",
		"--cache-ram", "256",
		"--jinja",
		"--host", "127.0.0.1",
		"--port", fmt.Sprintf("%d", port),
	}

	cmd := exec.Command(binPath, args...)
	cmd.Dir = filepath.Dir(binPath)
	cmd.Env = append(os.Environ(), "CUDA_MODULE_LOADING=LAZY")
	// Silencieux dans le terminal (évite le spam INFO/DEBUG)
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard

	log.Printf("[Passeur][MTP] Démarrage worker haute perf (draft-mtp + ngram-mod, -cmoe, ctx=%d, threads=%d)...", ctxSize, threads)
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start llama-server: %w", err)
	}

	sc := &Sidecar{
		cmd:     cmd,
		baseURL: fmt.Sprintf("http://127.0.0.1:%d", port),
		client:  &http.Client{Timeout: 0},
	}

	// Attente /health (max 120s pour les gros modèles)
	deadline := time.Now().Add(120 * time.Second)
	healthClient := &http.Client{Timeout: 2 * time.Second}
	for time.Now().Before(deadline) {
		resp, err := healthClient.Get(sc.baseURL + "/health")
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				log.Printf("[Passeur][MTP] Worker prêt sur %s (draft-mtp + ngram-mod actifs)", sc.baseURL)
				return sc, nil
			}
		}
		time.Sleep(500 * time.Millisecond)
	}

	sc.Close()
	return nil, fmt.Errorf("timeout démarrage llama-server sur %s", sc.baseURL)
}

func (sc *Sidecar) Close() {
	if sc != nil && sc.cmd != nil && sc.cmd.Process != nil {
		_ = sc.cmd.Process.Kill()
		_, _ = sc.cmd.Process.Wait()
	}
}

func (sc *Sidecar) GenerateStream(
	ctx context.Context,
	formattedPrompt string,
	preset engine.CalibrationPreset,
	maxTokens int,
	onToken func(piece string) error,
) (GenerateResult, error) {
	tStart := time.Now()
	if maxTokens <= 0 {
		maxTokens = 2048
	}

	bodyMap := map[string]any{
		"prompt":           formattedPrompt,
		"n_predict":        maxTokens,
		"temperature":      preset.Sampling.Temperature,
		"top_p":            preset.Sampling.TopP,
		"repeat_penalty":   preset.Sampling.RepeatPenalty,
		"presence_penalty": 0.5,
		"stream":           true,
		"stop":             []string{"<|im_end|>", "<|endoftext|>"},
	}
	payload, _ := json.Marshal(bodyMap)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, sc.baseURL+"/completion", bytes.NewReader(payload))
	if err != nil {
		return GenerateResult{}, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := sc.client.Do(req)
	if err != nil {
		return GenerateResult{}, err
	}
	defer resp.Body.Close()

	var (
		outBuf      strings.Builder
		ttftMs      float64
		decodeStart time.Time
		generated   int
		promptToks  int
	)

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)

	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		data := strings.TrimPrefix(line, "data: ")
		var ev struct {
			Content         string `json:"content"`
			Stop            bool   `json:"stop"`
			TokensEvaluated int    `json:"tokens_evaluated"`
			TokensPredicted int    `json:"tokens_predicted"`
		}
		if err := json.Unmarshal([]byte(data), &ev); err != nil {
			continue
		}
		if ev.TokensEvaluated > 0 {
			promptToks = ev.TokensEvaluated
		}
		if ev.Content != "" {
			if generated == 0 {
				ttftMs = float64(time.Since(tStart).Microseconds()) / 1000.0
				decodeStart = time.Now()
			}
			outBuf.WriteString(ev.Content)
			generated++
			if onToken != nil {
				if err := onToken(ev.Content); err != nil {
					return GenerateResult{}, err
				}
			}
		}
		if ev.Stop {
			if ev.TokensPredicted > generated {
				generated = ev.TokensPredicted
			}
			break
		}
	}

	decodeDur := time.Since(decodeStart).Seconds()
	tokPerS := 0.0
	if decodeDur > 0 && generated > 0 {
		tokPerS = float64(generated) / decodeDur
	}

	return GenerateResult{
		Text:          outBuf.String(),
		PromptTokens:  promptToks,
		OutputTokens:  generated,
		TTFTMs:        ttftMs,
		DecodeTokPerS: tokPerS,
	}, nil
}
