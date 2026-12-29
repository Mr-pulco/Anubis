package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"anubis/internal/balance"
	"anubis/internal/embaumement"
	"anubis/internal/engine"
	"anubis/internal/passeur"
	"anubis/internal/presets"
	"anubis/internal/reclaimer"
	"anubis/internal/telemetry"
)

func TestHelloTokenSSEAndEndpoints(t *testing.T) {
	dir := t.TempDir()
	arch, _ := balance.NewArchiveStore(dir)
	kv, _ := embaumement.NewStore(dir)
	tok := balance.NewTokenizer()
	comp := balance.NewCompactor(tok, arch)
	defer comp.Close()

	flags := engine.FeatureFlags{
		MVPMode:       false,
		EnablePreheat: true,
		EnablePresets: true,
		EnableUI:      true,
	}
	pas, err := passeur.New(passeur.Config{
		DLLPath: "../../anubis_core.dll",
		Flags:   flags,
	}, tok)
	if err != nil {
		t.Fatalf("passeur.New: %v", err)
	}
	defer pas.Close()

	if !pas.UsingNativeDLL() {
		t.Fatalf("anubis_core.dll devrait être chargée pendant le test")
	}

	pm := presets.NewManager()
	rec := reclaimer.New(reclaimer.DefaultConfig())
	tel := telemetry.NewCollector()

	srv := New(comp, tok, kv, pas, pm, rec, tel, flags, "Qwen4-35B-A3B.gguf")
	h := srv.Handler()

	// 1. Activation atomique d'un preset
	req := httptest.NewRequest(http.MethodPost, "/v1/presets/activate", bytes.NewBufferString(`{"preset_id":"cyber_audit"}`))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("activate preset échoué: code=%d body=%s", w.Code, w.Body.String())
	}

	// 2. Préchauffage free_text
	req = httptest.NewRequest(http.MethodPost, "/v1/experts/preheat", bytes.NewBufferString(`{"mode":"free_text","text":"analyse wireshark cve-2025","vram_budget_mb":1200}`))
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("preheat échoué: code=%d body=%s", w.Code, w.Body.String())
	}

	// 3. Validation "Hello Token" SSE sur /v1/chat/completions jusqu'à [DONE]
	chatPayload, _ := json.Marshal(map[string]any{
		"model":  "Qwen4-35B-A3B.gguf",
		"stream": true,
		"messages": []map[string]string{
			{"role": "user", "content": "Hello Token Anubis"},
		},
	})
	req = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(chatPayload))
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("chat completions SSE échoué: code=%d body=%s", w.Code, w.Body.String())
	}
	bodyStr := w.Body.String()
	if !strings.Contains(bodyStr, "data: [DONE]") || !strings.Contains(bodyStr, "chat.completion.chunk") {
		t.Fatalf("flux SSE incomplet: %s", bodyStr)
	}

	// 4. Métriques Prometheus & UI embarquée
	req = httptest.NewRequest(http.MethodGet, "/metrics", nil)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "decode_tok_per_s") {
		t.Fatalf("/metrics invalide: code=%d", w.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/ui", nil)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "ANUBIS") {
		t.Fatalf("/ui invalide: code=%d", w.Code)
	}
}
