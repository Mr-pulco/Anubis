package stt

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

const sttWorkerScript = `
import json, sys
import av
import numpy as np
from faster_whisper import WhisperModel

def decode_audio_16k(path):
    resampler = av.AudioResampler(format="fltp", layout="mono", rate=16000)
    chunks = []
    with av.open(path) as container:
        for frame in container.decode(audio=0):
            for out_frame in resampler.resample(frame):
                chunks.append(out_frame.to_ndarray()[0])
        for out_frame in resampler.resample(None):
            chunks.append(out_frame.to_ndarray()[0])
    if not chunks:
        return np.zeros((0,), dtype=np.float32)
    audio = np.concatenate(chunks).astype(np.float32)
    peak = float(np.max(np.abs(audio))) if audio.size > 0 else 0.0
    if 0.0005 < peak < 0.35:
        audio = audio * (0.65 / peak)
    return audio

model = WhisperModel("base", device="cpu", compute_type="int8", cpu_threads=4)
sys.stdout.write(json.dumps({"ready": True}) + "\n")
sys.stdout.flush()

for line in sys.stdin:
    line = line.strip()
    if not line:
        continue
    try:
        req = json.loads(line)
        path = req["path"]
        lang = req.get("lang", "fr")
        audio = decode_audio_16k(path)
        if audio.size < 1600:
            sys.stdout.write(json.dumps({"text": ""}) + "\n")
        else:
            segments, _ = model.transcribe(audio, language=lang, beam_size=2, vad_filter=False, condition_on_previous_text=False)
            text = " ".join(s.text.strip() for s in segments).strip()
            sys.stdout.write(json.dumps({"text": text}) + "\n")
    except Exception as e:
        sys.stdout.write(json.dumps({"error": str(e)}) + "\n")
    sys.stdout.flush()
`

// Engine gère un worker persistant faster-whisper pour la transcription locale.
type Engine struct {
	mu     sync.Mutex
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout *bufio.Reader
	ready  bool
}

// NewEngine crée un moteur STT paresseux (démarré au premier appel vocal).
func NewEngine() *Engine {
	return &Engine{}
}

func (e *Engine) ensureStarted(ctx context.Context) error {
	if e.ready && e.cmd != nil && e.cmd.ProcessState == nil {
		return nil
	}
	py := "python"
	if _, err := exec.LookPath(py); err != nil {
		if _, err2 := exec.LookPath("py"); err2 == nil {
			py = "py"
		} else {
			return errors.New("python introuvable pour STT")
		}
	}
	args := []string{"-u", "-c", sttWorkerScript}
	if py == "py" {
		args = append([]string{"-3"}, args...)
	}
	cmd := exec.Command(py, args...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("démarrage worker stt: %w", err)
	}

	br := bufio.NewReader(stdoutPipe)
	readyCh := make(chan error, 1)
	go func() {
		line, err := br.ReadString('\n')
		if err != nil {
			readyCh <- err
			return
		}
		var resp struct {
			Ready bool   `json:"ready"`
			Error string `json:"error"`
		}
		if err := json.Unmarshal([]byte(line), &resp); err != nil {
			readyCh <- err
			return
		}
		if !resp.Ready {
			readyCh <- errors.New(resp.Error)
			return
		}
		readyCh <- nil
	}()

	select {
	case err := <-readyCh:
		if err != nil {
			_ = cmd.Process.Kill()
			return fmt.Errorf("init faster-whisper: %w", err)
		}
	case <-ctx.Done():
		_ = cmd.Process.Kill()
		return ctx.Err()
	case <-time.After(60 * time.Second):
		_ = cmd.Process.Kill()
		return errors.New("timeout chargement modèle STT")
	}

	e.cmd = cmd
	e.stdin = stdin
	e.stdout = br
	e.ready = true
	return nil
}

// Transcribe transcrit un flux audio (webm/ogg/wav/mp3) en texte français.
func (e *Engine) Transcribe(ctx context.Context, audioBytes []byte, ext string) (string, error) {
	if len(audioBytes) == 0 {
		return "", errors.New("audio vide")
	}
	if ext == "" {
		ext = ".webm"
	}
	if !strings.HasPrefix(ext, ".") {
		ext = "." + ext
	}

	tmp, err := os.CreateTemp("", "anubis-stt-*"+ext)
	if err != nil {
		return "", err
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(audioBytes); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return "", err
	}
	_ = tmp.Close()
	defer os.Remove(tmpPath)

	e.mu.Lock()
	defer e.mu.Unlock()

	if err := e.ensureStarted(ctx); err != nil {
		return "", err
	}

	reqLine, _ := json.Marshal(map[string]string{
		"path": tmpPath,
		"lang": "fr",
	})
	if _, err := e.stdin.Write(append(reqLine, '\n')); err != nil {
		e.ready = false
		return "", err
	}

	type sttResp struct {
		Text  string `json:"text"`
		Error string `json:"error"`
	}
	resCh := make(chan sttResp, 1)
	errCh := make(chan error, 1)
	go func() {
		line, err := e.stdout.ReadString('\n')
		if err != nil {
			errCh <- err
			return
		}
		var r sttResp
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			errCh <- err
			return
		}
		resCh <- r
	}()

	select {
	case err := <-errCh:
		e.ready = false
		return "", err
	case r := <-resCh:
		if r.Error != "" {
			return "", errors.New(r.Error)
		}
		return r.Text, nil
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// Close arrête proprement le worker Python s'il est actif.
func (e *Engine) Close() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.stdin != nil {
		_ = e.stdin.Close()
	}
	if e.cmd != nil && e.cmd.Process != nil {
		_ = e.cmd.Process.Kill()
	}
	e.ready = false
}
