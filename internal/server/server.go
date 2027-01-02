package server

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
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"anubis/internal/agent"
	"anubis/internal/balance"
	"anubis/internal/companion"
	"anubis/internal/embaumement"
	"anubis/internal/engine"
	"anubis/internal/passeur"
	"mire"
	"anubis/internal/presets"
	"anubis/internal/providers"
	"anubis/internal/reclaimer"
	"anubis/internal/telemetry"
	"anubis/internal/tts"
	"anubis/ui"
)

// PipelineTuneConfig regroupe les réglages ajustables à chaud de Mire, Écume et Sillage.
type PipelineTuneConfig struct {
	MireEnabled         bool    `json:"mire_enabled"`
	MireMarginThreshold float32 `json:"mire_margin_threshold"`
	MirePreheatMoE      bool    `json:"mire_preheat_moe"`

	EcumeEnabled        bool    `json:"ecume_enabled"`
	EcumeAutoArchivePct int     `json:"ecume_auto_archive_pct"`
	EcumePinnedTurns    int     `json:"ecume_pinned_turns"`

	SillageRAGTopK    int     `json:"sillage_rag_top_k"`
	SillageRAGMinScore float32 `json:"sillage_rag_min_score"`
	SillageMemoryTopK int     `json:"sillage_memory_top_k"`
}

func defaultPipelineTune() PipelineTuneConfig {
	return PipelineTuneConfig{
		MireEnabled:         true,
		MireMarginThreshold: 0.05,
		MirePreheatMoE:      true,
		EcumeEnabled:        true,
		EcumeAutoArchivePct: 85,
		EcumePinnedTurns:    3,
		SillageRAGTopK:      4,
		SillageRAGMinScore:  0.15,
		SillageMemoryTopK:   5,
	}
}

// Server est la couche 1 : API HTTP OpenAI-compat, presets, preheat, télémétrie SSE et UI embarquée.
type Server struct {
	compactor    *balance.Compactor
	tokenizer    *balance.Tokenizer
	kvStore      *embaumement.Store
	passeur      *passeur.Passeur
	presets      *presets.Manager
	apiPresets   *presets.Manager
	providers    *providers.Manager
	reclaimer    *reclaimer.Reclaimer
	telemetry    *telemetry.Collector
	logHub       *telemetry.LogHub
	agentRunner  *agent.Runner
	companion    *companion.Tracker
	news         *companion.NewsFetcher
	ragIdx       *balance.SillageRAGIndex
	ragEnabled   bool
	vault        *balance.VaultStore
	memory       *balance.MemoryStore
	pipelineMu   sync.RWMutex
	pipelineTune PipelineTuneConfig
	widget       *widgetProc
	listenAddr   string
	startedAt    time.Time
	flags        engine.FeatureFlags
	modelName    string
	mux          *http.ServeMux
}

func New(
	compactor *balance.Compactor,
	tok *balance.Tokenizer,
	kvStore *embaumement.Store,
	pas *passeur.Passeur,
	pm *presets.Manager,
	rec *reclaimer.Reclaimer,
	tel *telemetry.Collector,
	flags engine.FeatureFlags,
	modelName string,
) *Server {
	if modelName == "" {
		modelName = "anubis-hybrid-moe"
	}
	nf := companion.NewNewsFetcher()
	nf.SetStorePath(".anubis_data/news_sources.json")
	ragIdx := balance.NewSillageRAGIndex(64, 4)
	ragEnabled := false
	if err := ragIdx.Load(filepath.Join(".anubis_data", "rag_index.json")); err == nil {
		if n, _ := ragIdx.Stats(); n > 0 {
			ragEnabled = true
		}
	}
	apiPM := presets.NewManager()
	_ = apiPM.LoadCustom(filepath.Join(".anubis_data", "custom_presets_api.json"))
	s := &Server{
		compactor:  compactor,
		tokenizer:  tok,
		kvStore:    kvStore,
		passeur:    pas,
		presets:    pm,
		apiPresets: apiPM,
		providers:  providers.NewManager(filepath.Join(".anubis_data", "providers.json")),
		reclaimer: rec,
		telemetry: tel,
		companion: companion.NewTracker(),
		news:      nf,
		ragIdx:     ragIdx,
		ragEnabled: ragEnabled,
		vault:        balance.NewVaultStore(filepath.Join(".anubis_data", "vault")),
		memory:       balance.NewMemoryStore(".anubis_data"),
		pipelineTune: defaultPipelineTune(),
		widget:       newWidgetProc(),
		startedAt:    time.Now(),
		flags:        flags,
		modelName:    modelName,
		mux:          http.NewServeMux(),
	}
	s.loadPipelineTune()
	s.routes()
	return s
}

func (s *Server) SetLogHub(h *telemetry.LogHub) {
	s.logHub = h
}

func (s *Server) SetAgentRunner(r *agent.Runner) {
	s.agentRunner = r
}

func (s *Server) activePresets() (*presets.Manager, bool) {
	if s.providers != nil {
		if _, useExt := s.providers.Active(); useExt && s.apiPresets != nil {
			return s.apiPresets, true
		}
	}
	return s.presets, false
}

func (s *Server) Handler() http.Handler {
	return s.mux
}

func (s *Server) routes() {
	s.mux.HandleFunc("GET /healthz", s.handleHealth)
	s.mux.HandleFunc("GET /v1/models", s.handleModels)
	s.mux.HandleFunc("POST /v1/chat/completions", s.handleChatCompletions)
	s.mux.HandleFunc("GET /v1/presets", s.handleListPresets)
	s.mux.HandleFunc("POST /v1/presets/activate", s.handleActivatePreset)
	s.mux.HandleFunc("POST /v1/presets/update", s.handleUpdatePreset)
	s.mux.HandleFunc("POST /v1/presets/create", s.handleCreatePreset)
	s.mux.HandleFunc("POST /v1/presets/delete", s.handleDeletePreset)
	s.mux.HandleFunc("POST /v1/experts/preheat", s.handlePreheat)
	s.mux.HandleFunc("GET /v1/telemetry/stream", s.handleTelemetrySSE)
	s.mux.HandleFunc("GET /v1/logs", s.handleLogs)
	s.mux.HandleFunc("POST /v1/branches/fork", s.handleForkBranch)
	s.mux.HandleFunc("POST /v1/presets/route", s.handleRoutePreset)
	s.mux.HandleFunc("GET /metrics", s.handleMetrics)
	s.mux.HandleFunc("GET /v1/tts/voices", s.handleTTSVoices)
	s.mux.HandleFunc("POST /v1/tts/config", s.handleTTSConfig)
	s.mux.HandleFunc("POST /v1/tts", s.handleTTS)
	s.mux.HandleFunc("POST /v1/companion/tick", s.handleCompanionTick)
	s.mux.HandleFunc("GET /v1/companion/widget", s.handleCompanionWidget)
	s.mux.HandleFunc("POST /v1/companion/widget", s.handleCompanionWidget)
	s.mux.HandleFunc("GET /v1/companion/net", s.handleCompanionNet)
	s.mux.HandleFunc("POST /v1/companion/net", s.handleCompanionNet)
	s.mux.HandleFunc("GET /v1/agent/pending", s.handleAgentPending)
	s.mux.HandleFunc("POST /v1/agent/approve", s.handleAgentApprove)
	s.mux.HandleFunc("GET /v1/agent/dir", s.handleAgentDir)
	s.mux.HandleFunc("POST /v1/agent/dir", s.handleAgentDir)
	s.mux.HandleFunc("GET /v1/chats", s.handleListChats)
	s.mux.HandleFunc("POST /v1/chats/save", s.handleSaveChat)
	s.mux.HandleFunc("POST /v1/chats/load", s.handleLoadChat)
	s.mux.HandleFunc("POST /v1/chats/rename", s.handleRenameChat)
	s.mux.HandleFunc("POST /v1/chats/delete", s.handleDeleteChat)
	s.mux.HandleFunc("POST /v1/bench/quick", s.handleQuickBench)
	s.mux.HandleFunc("POST /v1/fetch-url", s.handleFetchURL)
	s.mux.HandleFunc("GET /v1/providers", s.handleListProviders)
	s.mux.HandleFunc("POST /v1/providers/save", s.handleSaveProvider)
	s.mux.HandleFunc("POST /v1/providers/delete", s.handleDeleteProvider)
	s.mux.HandleFunc("POST /v1/providers/activate", s.handleActivateProvider)
	s.mux.HandleFunc("POST /v1/providers/models", s.handleListProviderModels)
	s.mux.HandleFunc("GET /v1/models/local", s.handleListLocalModels)
	s.mux.HandleFunc("POST /v1/models/local/switch", s.handleSwitchLocalModel)
	s.mux.HandleFunc("GET /v1/models/local/tune", s.handleGetLocalTune)
	s.mux.HandleFunc("POST /v1/models/local/tune", s.handleSetLocalTune)
	s.mux.HandleFunc("GET /v1/hardware/autocalibrate", s.handleAutoCalibrate)
	s.mux.HandleFunc("POST /v1/hardware/autocalibrate/apply", s.handleApplyAutoCalibrate)
	s.mux.HandleFunc("GET /v1/agent/files", s.handleAgentFiles)
	s.mux.HandleFunc("GET /v1/rag/status", s.handleRAGStatus)
	s.mux.HandleFunc("POST /v1/rag/index", s.handleRAGIndex)
	s.mux.HandleFunc("POST /v1/rag/toggle", s.handleRAGToggle)
	s.mux.HandleFunc("GET /v1/vault", s.handleVaultList)
	s.mux.HandleFunc("POST /v1/vault/pin", s.handleVaultPin)
	s.mux.HandleFunc("POST /v1/vault/delete", s.handleVaultDelete)
	s.mux.HandleFunc("GET /v1/memory", s.handleMemoryList)
	s.mux.HandleFunc("POST /v1/memory/add", s.handleMemoryAdd)
	s.mux.HandleFunc("POST /v1/memory/delete", s.handleMemoryDelete)
	s.mux.HandleFunc("POST /v1/memory/feedback", s.handleMemoryFeedback)
	s.mux.HandleFunc("POST /v1/mire/route", s.handleMireRoute)
	s.mux.HandleFunc("GET /v1/pipeline/tune", s.handleGetPipelineTune)
	s.mux.HandleFunc("POST /v1/pipeline/tune", s.handleSetPipelineTune)
	s.mux.HandleFunc("GET /ui", s.handleUI)
	s.mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			http.Redirect(w, r, "/ui", http.StatusFound)
			return
		}
		http.NotFound(w, r)
	})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	pm, _ := s.activePresets()
	writeJSON(w, http.StatusOK, map[string]any{
		"status":     "ok",
		"model":      s.modelName,
		"native_dll": s.passeur.UsingNativeDLL(),
		"sillage":    s.passeur.SillageActive(),
		"preset":     pm.Active().ID,
	})
}

func (s *Server) handleModels(w http.ResponseWriter, _ *http.Request) {
	items := []map[string]any{
		{
			"id":       s.modelName,
			"object":   "model",
			"owned_by": "anubis-local",
		},
	}
	curPath := ""
	if s.passeur != nil {
		curPath = s.passeur.ModelPath()
	}
	for _, m := range scanLocalGGUFModels(curPath) {
		if m.Name == s.modelName {
			continue
		}
		items = append(items, map[string]any{
			"id":       m.Name,
			"object":   "model",
			"owned_by": "anubis-gguf",
			"path":     m.Path,
		})
	}
	if s.providers != nil {
		for _, p := range s.providers.List() {
			items = append(items, map[string]any{
				"id":       "api:" + p.ID,
				"object":   "model",
				"owned_by": p.Kind,
				"model":    p.Model,
				"name":     p.Name,
			})
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"object": "list",
		"data":   items,
	})
}

type chatCompletionReq struct {
	Model          string               `json:"model"`
	Messages       []balance.Message    `json:"messages"`
	Tools          []presets.OpenAITool `json:"tools,omitempty"`
	Stream         bool                 `json:"stream"`
	MaxTokens      int                  `json:"max_tokens"`
	Temperature    *float32             `json:"temperature"`
	PresetID       string               `json:"preset_id,omitempty"`
	EnableThinking  bool                 `json:"enable_thinking,omitempty"`
	ReasoningEffort string               `json:"reasoning_effort,omitempty"`
	AutoRoute       bool                 `json:"auto_route,omitempty"`
	AgentMode      bool                 `json:"agent_mode,omitempty"`
	ClarifyMode    bool                 `json:"clarify_mode,omitempty"`
	RequireConfirm bool                 `json:"require_confirm,omitempty"`
}

func (s *Server) handleChatCompletions(w http.ResponseWriter, r *http.Request) {
	var req chatCompletionReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "JSON invalide: " + err.Error()})
		return
	}
	if len(req.Messages) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "messages vide"})
		return
	}

	pt := s.getPipelineTune()
	pm, isAPI := s.activePresets()
	preset := pm.Active()
	if req.PresetID != "" && s.flags.EnablePresets {
		if p, err := pm.SetActive(req.PresetID); err == nil {
			preset = p
		}
	} else if req.AutoRoute && s.flags.EnablePresets {
		lastTxt := req.Messages[len(req.Messages)-1].Content
		if matchedID, ok := pm.MatchRouterHint(lastTxt); ok && matchedID != preset.ID {
			if p, err := pm.SetActive(matchedID); err == nil {
				preset = p
				if !isAPI {
					s.passeur.SetThreads(uint32(p.Thermal.MaxCPUThreads), 8)
				}
				log.Printf("[RouterHint] Auto-bascule vers '%s'", p.ID)
			}
		} else if pt.MireEnabled && !isAPI && s.passeur != nil && s.passeur.UsingLlamaBackend() {
			if mireID, ok := s.routePresetWithMire(r.Context(), pm, lastTxt); ok && mireID != preset.ID {
				if p, err := pm.SetActive(mireID); err == nil {
					preset = p
					s.passeur.SetThreads(uint32(p.Thermal.MaxCPUThreads), 8)
					if pt.MirePreheatMoE && s.flags.EnablePreheat && !s.flags.MVPMode && len(p.PinnedExperts) > 0 {
						_, _, _ = s.passeur.Preheat(p.PinnedExperts, p.ExpertVRAMBudgetMB)
					}
					log.Printf("[Mire][AutoRoute] Auto-bascule réflexe vers '%s' (marge=%.2f, preheat_moe=%v)", p.ID, pt.MireMarginThreshold, pt.MirePreheatMoE)
				}
			}
		}
	}
	if req.Temperature != nil {
		preset.Sampling.Temperature = *req.Temperature
	}
	if len(req.Tools) > 0 {
		req.Tools = presets.PruneTools(req.Tools, preset.ToolsAndGrammar)
	}

	// Injection du system prompt du profil (+ instructions outils si Mode Agent + actus Internet si demandé)
	msgs := make([]balance.Message, 0, len(req.Messages)+1)
	extraSys := ""
	if req.AgentMode && s.agentRunner != nil {
		extraSys += s.agentRunner.SystemInstructionsWithExec(preset.ToolsAndGrammar.AllowedTools, req.RequireConfirm || s.agentRunner.AllowExec())
	}
	if req.ClarifyMode {
		extraSys += "\n[MODE CLARIFICATION]\nSi la demande de l'utilisateur manque de précision ou comporte plusieurs options possibles, pose d'abord 1 à 3 questions courtes avec des propositions cliquables au format exact :\n[CHOIX: Ta question ? | Option 1 | Option 2 | Option 3]\nAttends sa réponse avant d'agir.\n"
	}
	lastUserMsg := req.Messages[len(req.Messages)-1].Content
	// Résolution des mentions @fichier dans le dernier message utilisateur
	if s.agentRunner != nil && strings.Contains(lastUserMsg, "@") {
		if injected := resolveAtMentions(s.agentRunner.WorkDir(), lastUserMsg); injected != "" {
			req.Messages[len(req.Messages)-1].Content += injected
		}
	}
	// Auto-apprentissage & injection de la Mémoire Long-Terme
	if s.memory != nil {
		if learned, ok := s.memory.LearnFromMessage(lastUserMsg); ok {
			log.Printf("[Memory][AUTO] Nouveau souvenir appris (%s): %s", learned.Kind, learned.Text)
		}
		if pt.SillageMemoryTopK > 0 {
			if memCtx := s.memory.BuildContext(lastUserMsg, pt.SillageMemoryTopK); memCtx != "" {
				extraSys += memCtx
			}
		}
	}
	// Injection du Coffre de fichiers persistant (Vault : résumé par défaut, complet sur "lis mieux" ou épinglage)
	if s.vault != nil {
		if vCtx := s.vault.BuildContext(lastUserMsg); vCtx != "" {
			extraSys += vCtx
		}
	}
	// Injection RAG Codebase Sillage si index actif
	if s.ragEnabled && s.ragIdx != nil && lastUserMsg != "" && pt.SillageRAGTopK > 0 {
		if hits := s.ragIdx.Search(lastUserMsg, pt.SillageRAGTopK); len(hits) > 0 {
			var rb strings.Builder
			for _, h := range hits {
				if h.Score < pt.SillageRAGMinScore {
					continue
				}
				rb.WriteString("\n" + h.Text + "\n")
			}
			if rb.Len() > 0 {
				extraSys += "\n\n[RAG CODEBASE SILLAGE — Extraits pertinents]" + rb.String()
			}
		}
	}
	// Enrichissement des pièces jointes (URL web extraite en direct + métadonnées image/vidéo/audio)
	for mi := range req.Messages {
		if len(req.Messages[mi].Attachments) == 0 {
			continue
		}
		var attCtx strings.Builder
		for _, att := range req.Messages[mi].Attachments {
			switch att.Type {
			case "url":
				txt := att.ExtractedText
				if txt == "" && att.URL != "" {
					fCtx, fCancel := context.WithTimeout(r.Context(), 6*time.Second)
					_, txt, _ = fetchURLReadable(fCtx, att.URL)
					fCancel()
				}
				if txt != "" {
					attCtx.WriteString(fmt.Sprintf("\n[Contenu URL %s]\n%s\n", att.URL, txt))
				} else if att.URL != "" {
					attCtx.WriteString(fmt.Sprintf("\n[Lien URL joint: %s]\n", att.URL))
				}
			case "file":
				if att.ExtractedText != "" {
					if s.vault != nil {
						_, _ = s.vault.SaveFile(att.Name, att.ExtractedText)
					}
					attCtx.WriteString(fmt.Sprintf("\n[Fichier joint %s]\n%s\n", att.Name, att.ExtractedText))
				} else if att.Name != "" {
					attCtx.WriteString(fmt.Sprintf("\n[Fichier joint: %s (%s, %d octets)]\n", att.Name, att.Mime, att.Size))
				}
			case "image", "video", "audio":
				attCtx.WriteString(fmt.Sprintf("\n[Pièce jointe %s: %s (%s, %d octets) — noter que ce modèle GGUF texte sans projecteur vision/audio ne décode pas les pixels/ondes bruts]\n",
					att.Type, att.Name, att.Mime, att.Size))
			}
		}
		if attCtx.Len() > 0 {
			req.Messages[mi].Content += attCtx.String()
		}
	}
	if s.news != nil && s.news.IsEnabled() && companion.NeedsInternetLookup(lastUserMsg) {
		newsCtx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
		items := s.news.FetchContextForQuery(newsCtx, lastUserMsg)
		cancel()
		if len(items) > 0 {
			var nb strings.Builder
			nb.WriteString("\n\n[DONNÉES INTERNET EN DIRECT — Sites configurés & Actualités]\n")
			for _, it := range items {
				if it.IsVideo {
					nb.WriteString(fmt.Sprintf("- [YouTube: %s] %s (%s)\n", it.Author, it.Title, it.PubDate))
				} else {
					nb.WriteString(fmt.Sprintf("- [%s] %s (%s)\n", it.Source, it.Title, it.PubDate))
				}
			}
			nb.WriteString("Réponds directement en utilisant uniquement ces informations réelles récupérées sur Internet (cite les sources/chaînes et titres). N'invente rien.\n")
			extraSys += nb.String()
		}
	}
	sysContent := preset.SystemPrompt + extraSys
	if s.providers != nil {
		if reqModel := strings.TrimSpace(req.Model); reqModel != "" && reqModel != "anubis" && reqModel != s.modelName {
			targetID := strings.TrimPrefix(reqModel, "api:")
			if extProv, ok := s.providers.Get(targetID); ok {
				s.proxyExternalChat(w, r, extProv, preset, req, sysContent)
				return
			}
			for _, p := range s.providers.List() {
				if strings.EqualFold(p.Model, reqModel) || strings.EqualFold(p.Name, reqModel) {
					if extProv, ok := s.providers.Get(p.ID); ok {
						s.proxyExternalChat(w, r, extProv, preset, req, sysContent)
						return
					}
				}
			}
		}
		if extProv, useExt := s.providers.Active(); useExt {
			s.proxyExternalChat(w, r, extProv, preset, req, sysContent)
			return
		}
	}
	if s.passeur != nil && !s.passeur.UsingLlamaBackend() && s.passeur.ModelPath() != "" {
		if err := s.passeur.EnsureModelLoaded(); err != nil {
			log.Printf("[Passeur] Chargement différé impossible: %v", err)
		} else if s.flags.EnablePreheat && !s.flags.MVPMode {
			_, _, _ = s.passeur.Preheat(preset.PinnedExperts, preset.ExpertVRAMBudgetMB)
		}
	}
	if len(req.Messages) > 0 && req.Messages[0].Role == "system" {
		msgs = append(msgs, balance.Message{Role: "system", Content: req.Messages[0].Content + extraSys})
		msgs = append(msgs, req.Messages[1:]...)
	} else {
		if sysContent != "" {
			msgs = append(msgs, balance.Message{Role: "system", Content: sysContent})
		}
		msgs = append(msgs, req.Messages...)
	}

	// La Balance : en mode MVP pur sans compaction si MVPMode && court, sinon pipeline BM25
	var promptTokens []int32
	var compactMs float64
	var formattedPrompt string
	if s.flags.MVPMode && len(msgs) <= 2 {
		for _, m := range msgs {
			promptTokens = append(promptTokens, s.tokenizer.Encode(m.Content)...)
		}
		formattedPrompt = s.formatPrompt(msgs, req.EnableThinking)
	} else {
		comp := s.compactor.Compact(msgs, preset.Compactor)
		promptTokens = comp.FlatTokens
		compactMs = comp.DurationMs
		if comp.ArchivedCount > 0 || comp.ReinjectedCount > 0 {
			if comp.ArchivedCount > 0 && s.memory != nil {
				_, _ = s.memory.Add("fact", fmt.Sprintf("Compaction auto (%d segments archivés) sur requête : %.80s", comp.ArchivedCount, req.Messages[len(req.Messages)-1].Content))
			}
			// La Balance a filtré/réinjecté des blocs : reconstruit le prompt depuis les chunks retenus
			compMsgs := make([]balance.Message, 0, len(comp.Chunks))
			for _, ch := range comp.Chunks {
				role := ch.Role
				if role == "" {
					role = "user"
				}
				if ch.Flags&engine.ChunkFlagPinnedSystem != 0 || ch.Flags&engine.ChunkFlagReinjected != 0 {
					role = "system"
				}
				compMsgs = append(compMsgs, balance.Message{Role: role, Content: ch.RawText})
			}
			formattedPrompt = s.formatPrompt(compMsgs, req.EnableThinking)
		} else {
			formattedPrompt = s.formatPrompt(msgs, req.EnableThinking)
		}
	}

	lastUserText := msgs[len(msgs)-1].Content
	s.telemetry.SetActive(true)
	defer s.telemetry.SetActive(false)

	id := fmt.Sprintf("chatcmpl-anubis-%d", time.Now().UnixNano())
	created := time.Now().Unix()

	if req.Stream {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")
		flusher, ok := w.(http.Flusher)
		if !ok {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "streaming SSE non supporté"})
			return
		}

		var (
			streamStart = time.Now()
			firstTokAt  time.Time
			tokCount    int
			lastTelPush time.Time
			lastRes     passeur.GenerateResult
		)

		type sseDelta struct {
			Content string `json:"content"`
		}
		type sseChoice struct {
			Index int      `json:"index"`
			Delta sseDelta `json:"delta"`
		}
		type sseChunk struct {
			ID      string      `json:"id"`
			Object  string      `json:"object"`
			Created int64       `json:"created"`
			Model   string      `json:"model"`
			Choices []sseChoice `json:"choices"`
		}

		sseCh := make(chan string, 512)
		sseDone := make(chan struct{})
		errCh := make(chan error, 1)

		go func() {
			defer close(sseDone)
			chunkObj := sseChunk{
				ID:      id,
				Object:  "chat.completion.chunk",
				Created: created,
				Model:   s.modelName,
				Choices: []sseChoice{{Index: 0}},
			}
			for {
				piece, more := <-sseCh
				if !more {
					return
				}
				// Coalesce uniquement si plusieurs pièces sont déjà prêtes dans le canal, sinon flush immédiat
				var sb strings.Builder
				sb.WriteString(piece)
				for len(sseCh) > 0 && sb.Len() < 256 {
					p2, ok2 := <-sseCh
					if !ok2 {
						break
					}
					sb.WriteString(p2)
				}
				chunkObj.Choices[0].Delta.Content = sb.String()
				b, _ := json.Marshal(chunkObj)
				if _, wErr := fmt.Fprintf(w, "data: %s\n\n", b); wErr != nil {
					select {
					case errCh <- wErr:
					default:
					}
					return
				}
				flusher.Flush()
			}
		}()

		var closeSSEOnce sync.Once
		flushSSE := func() {
			closeSSEOnce.Do(func() {
				close(sseCh)
				<-sseDone
			})
		}
		defer flushSSE()

		emitPiece := func(piece string) error {
			select {
			case wErr := <-errCh:
				return wErr
			default:
			}
			tokCount++
			now := time.Now()
			if tokCount == 1 {
				firstTokAt = now
			}
			if tokCount == 1 || now.Sub(lastTelPush) >= 250*time.Millisecond {
				lastTelPush = now
				ttft := float64(firstTokAt.Sub(streamStart).Microseconds()) / 1000.0
				elapsed := now.Sub(firstTokAt).Seconds()
				liveTokS := 0.0
				if elapsed > 0.05 && tokCount > 1 {
					liveTokS = float64(tokCount-1) / elapsed
				}
				go func(ttftMs, tokS float64) {
					st := s.passeur.Stats()
					specRate := s.passeur.SpeculativeAcceptRate()
					s.telemetry.Update(func(ts *engine.TelemetrySnapshot) {
						ts.ActivePreset = preset.ID
						ts.PowerProfile = preset.Thermal.PowerProfile
						ts.TTFTMs = ttftMs
						ts.DecodeTokPerS = tokS
						ts.SpeculativeAcceptRate = specRate
						ts.PinnedRAMMB = float64(st.PinnedRAMBytes) / (1024 * 1024)
						ts.HotExpertsCount = st.HotExpertsCount
						ts.PinnedExpertsCount = st.PinnedExpertsCount
						ts.DMABubbleMs = st.LastDMABubbleMs
						ts.CUDAActive = st.CUDAActive != 0 || s.passeur.UsingLlamaBackend()
						ts.AVX2Active = st.AVX2Active != 0
					})
				}(ttft, liveTokS)
			}
			select {
			case sseCh <- piece:
				return nil
			case wErr := <-errCh:
				return wErr
			case <-r.Context().Done():
				return r.Context().Err()
			}
		}

		maxSteps := 1
		if req.AgentMode && s.agentRunner != nil {
			maxSteps = s.agentRunner.MaxSteps()
		}
		effMaxTok := req.MaxTokens
		if effMaxTok <= 0 {
			effMaxTok = preset.Thinking.MaxOutputTokens
		}
		autoContLeft := 3
		curMsgs := msgs
		curPrompt := formattedPrompt
		seenCalls := make(map[string]bool)

		for step := 0; step < maxSteps; step++ {
			res, err := s.passeur.GenerateStream(r.Context(), promptTokens, curPrompt, preset, req.MaxTokens, emitPiece)
			if err != nil {
				if r.Context().Err() != nil {
					durS := time.Since(firstTokAt).Seconds()
					if firstTokAt.IsZero() {
						durS = time.Since(streamStart).Seconds()
					}
					spd := 0.0
					if durS > 0.05 && tokCount > 1 {
						spd = float64(tokCount-1) / durS
					}
					log.Printf("[Chat][STOP] génération interrompue après %d tokens (dur=%.1fs, avg=%.1f tok/s)", tokCount, durS, spd)
					return
				}
				_, _ = fmt.Fprintf(w, "data: {\"error\":%q}\n\n", err.Error())
				flusher.Flush()
				return
			}
			lastRes = res

			// Auto-compaction + continuation transparente si la limite de tokens est atteinte sans EOS
			hasUnclosedFence := strings.Count(res.Text, "```")%2 == 1
			if (!req.AgentMode || s.agentRunner == nil) && autoContLeft > 0 && ((effMaxTok > 0 && res.OutputTokens >= effMaxTok) || hasUnclosedFence) {
				autoContLeft--
				maxSteps++
				curMsgs = append(curMsgs,
					balance.Message{Role: "assistant", Content: res.Text},
					balance.Message{Role: "user", Content: "Continue exactement là où tu t'es arrêté, sans répéter le début."},
				)
				comp := s.compactor.Compact(curMsgs, preset.Compactor)
				promptTokens = comp.FlatTokens
				compactMs += comp.DurationMs
				compMsgs := make([]balance.Message, 0, len(comp.Chunks))
				for _, ch := range comp.Chunks {
					role := ch.Role
					if role == "" {
						role = "user"
					}
					if ch.Flags&engine.ChunkFlagPinnedSystem != 0 || ch.Flags&engine.ChunkFlagReinjected != 0 {
						role = "system"
					}
					compMsgs = append(compMsgs, balance.Message{Role: role, Content: ch.RawText})
				}
				if len(compMsgs) == 0 {
					compMsgs = curMsgs
				}
				curPrompt = s.formatPrompt(compMsgs, req.EnableThinking)
				log.Printf("[Balance][AutoContinue] Limite %d tokens atteinte -> compaction (%.2fms) et suite automatique",
					effMaxTok, comp.DurationMs)
				continue
			}

			if !req.AgentMode || s.agentRunner == nil {
				break
			}
			calls := agent.ExtractToolCalls(res.Text)
			if len(calls) == 0 {
				break
			}

			var toolRespBuf strings.Builder
			executedNew := false
			for _, tc := range calls {
				sigBytes, _ := json.Marshal(tc)
				sig := string(sigBytes)
				if seenCalls[sig] {
					continue
				}
				seenCalls[sig] = true
				executedNew = true

				_ = emitPiece(fmt.Sprintf("\n\n> **[Agent · `%s`]**\n", tc.Name))
				out := s.executeAgentTool(r.Context(), tc, preset.ToolsAndGrammar.AllowedTools, req.RequireConfirm)
				log.Printf("[Agent] tool=%s out_bytes=%d", tc.Name, len(out))
				preview := out
				if len(preview) > 600 {
					preview = preview[:600] + "\n..."
				}
				_ = emitPiece("```\n" + preview + "\n```\n\n")
				fmt.Fprintf(&toolRespBuf, "<tool_response name=%q>\n%s\n</tool_response>\n", tc.Name, out)
			}
			if !executedNew {
				// Évite toute boucle infinie si le modèle répète un appel déjà exécuté
				break
			}

			toolRespBuf.WriteString("\nTu as reçu le résultat de l'outil ci-dessus. Réponds maintenant directement à l'utilisateur sans rappeler le même outil.")
			curMsgs = append(curMsgs,
				balance.Message{Role: "assistant", Content: res.Text},
				balance.Message{Role: "user", Content: toolRespBuf.String()},
			)
			curPrompt = s.formatPrompt(curMsgs, req.EnableThinking)
		}

		flushSSE()
		_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
		flusher.Flush()

		s.recordMetricsAfterGen(lastRes, compactMs, preset)
		log.Printf("[Chat][SSE] preset=%s agent=%v llama=%v prompt_toks=%d out_toks=%d ttft=%.1fms speed=%.1ftok/s compact=%.2fms",
			preset.ID, req.AgentMode, s.passeur.UsingLlamaBackend(), lastRes.PromptTokens, lastRes.OutputTokens, lastRes.TTFTMs, lastRes.DecodeTokPerS, compactMs)
		s.compactor.IndexAsync(preset.Compactor.RAGPartitionID, lastUserText+"\n"+lastRes.Text)
		return
	}

	// Mode non-streaming (supporte également le Mode Agent multi-étapes)
	maxSteps := 1
	if req.AgentMode && s.agentRunner != nil {
		maxSteps = s.agentRunner.MaxSteps()
	}
	curMsgs := msgs
	curPrompt := formattedPrompt
	curToks := promptTokens
	seenCalls := make(map[string]bool)
	var res passeur.GenerateResult

	for step := 0; step < maxSteps; step++ {
		var err error
		if step > 0 {
			curToks = s.tokenizer.Encode(curPrompt)
		}
		res, err = s.passeur.GenerateStream(r.Context(), curToks, curPrompt, preset, req.MaxTokens, nil)
		if err != nil {
			log.Printf("[Chat][ERR] %v", err)
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		if !req.AgentMode || s.agentRunner == nil {
			break
		}
		calls := agent.ExtractToolCalls(res.Text)
		if len(calls) == 0 {
			break
		}

		var toolRespBuf strings.Builder
		executedNew := false
		for _, tc := range calls {
			sigBytes, _ := json.Marshal(tc)
			sig := string(sigBytes)
			if seenCalls[sig] {
				continue
			}
			seenCalls[sig] = true
			executedNew = true
			out := s.executeAgentTool(r.Context(), tc, preset.ToolsAndGrammar.AllowedTools, req.RequireConfirm)
			log.Printf("[Agent] tool=%s out_bytes=%d", tc.Name, len(out))
			fmt.Fprintf(&toolRespBuf, "<tool_response name=%q>\n%s\n</tool_response>\n", tc.Name, out)
		}
		if !executedNew {
			break
		}
		toolRespBuf.WriteString("\nTu as reçu le résultat de l'outil ci-dessus. Réponds maintenant directement à l'utilisateur sans rappeler le même outil.")
		curMsgs = append(curMsgs,
			balance.Message{Role: "assistant", Content: res.Text},
			balance.Message{Role: "user", Content: toolRespBuf.String()},
		)
		curPrompt = s.formatPrompt(curMsgs, req.EnableThinking)
	}
	s.recordMetricsAfterGen(res, compactMs, preset)
	log.Printf("[Chat][JSON] preset=%s llama=%v prompt_toks=%d out_toks=%d ttft=%.1fms speed=%.1ftok/s compact=%.2fms",
		preset.ID, s.passeur.UsingLlamaBackend(), res.PromptTokens, res.OutputTokens, res.TTFTMs, res.DecodeTokPerS, compactMs)
	s.compactor.IndexAsync(preset.Compactor.RAGPartitionID, lastUserText+"\n"+res.Text)

	cleanOut := stripAgentMarkup(res.Text)
	if cleanOut == "" {
		cleanOut = res.Text
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"id":      id,
		"object":  "chat.completion",
		"created": created,
		"model":   s.modelName,
		"choices": []map[string]any{
			{
				"index": 0,
				"message": map[string]string{
					"role":    "assistant",
					"content": cleanOut,
				},
				"finish_reason": "stop",
			},
		},
		"usage": map[string]int{
			"prompt_tokens":     res.PromptTokens,
			"completion_tokens": res.OutputTokens,
			"total_tokens":      res.PromptTokens + res.OutputTokens,
		},
		"anubis_metrics": map[string]any{
			"ttft_ms":          res.TTFTMs,
			"decode_tok_per_s": res.DecodeTokPerS,
			"compact_ms":       compactMs,
		},
	})
}

func stripAgentMarkup(s string) string {
	for _, tag := range [][2]string{{"<tool_call>", "</tool_call>"}, {"<tool_response>", "</tool_response>"}} {
		for {
			start := strings.Index(s, tag[0])
			if start == -1 {
				break
			}
			end := strings.Index(s[start:], tag[1])
			if end == -1 {
				s = s[:start]
				break
			}
			s = s[:start] + s[start+end+len(tag[1]):]
		}
	}
	return strings.TrimSpace(s)
}

func (s *Server) formatPrompt(msgs []balance.Message, enableThinking bool) string {
	low := strings.ToLower(s.modelName)
	if strings.Contains(low, "mistral") || strings.Contains(low, "nemo") || strings.Contains(low, "ministral") {
		return formatMistral(msgs)
	}
	if strings.Contains(low, "gemma") {
		return formatGemma(msgs)
	}
	return formatChatML(msgs, enableThinking)
}

func formatMistral(msgs []balance.Message) string {
	var b strings.Builder
	var sysPrompt string
	idx := 0
	if len(msgs) > 0 && msgs[0].Role == "system" {
		sysPrompt = strings.TrimSpace(msgs[0].Content)
		idx = 1
	}
	firstUser := true
	for i := idx; i < len(msgs); i++ {
		m := msgs[i]
		role := m.Role
		if role == "" {
			role = "user"
		}
		if role == "user" || role == "system" {
			b.WriteString("[INST] ")
			if firstUser && sysPrompt != "" {
				b.WriteString(sysPrompt)
				b.WriteString("\n\n")
				firstUser = false
			}
			b.WriteString(m.Content)
			b.WriteString(" [/INST]")
		} else if role == "assistant" {
			b.WriteString(m.Content)
			b.WriteString("</s>")
		}
	}
	return b.String()
}

func formatGemma(msgs []balance.Message) string {
	var b strings.Builder
	var sysPrompt string
	idx := 0
	if len(msgs) > 0 && msgs[0].Role == "system" {
		sysPrompt = strings.TrimSpace(msgs[0].Content)
		idx = 1
	}
	firstUser := true
	for i := idx; i < len(msgs); i++ {
		m := msgs[i]
		role := m.Role
		if role == "assistant" {
			role = "model"
		} else if role == "" || role == "system" {
			role = "user"
		}
		b.WriteString("<start_of_turn>")
		b.WriteString(role)
		b.WriteByte('\n')
		if role == "user" && firstUser && sysPrompt != "" {
			b.WriteString(sysPrompt)
			b.WriteString("\n\n")
			firstUser = false
		}
		b.WriteString(m.Content)
		b.WriteString("<end_of_turn>\n")
	}
	b.WriteString("<start_of_turn>model\n")
	return b.String()
}

func formatChatML(msgs []balance.Message, enableThinking bool) string {
	var b strings.Builder
	for _, m := range msgs {
		role := m.Role
		if role == "" {
			role = "user"
		}
		b.WriteString("<|im_start|>")
		b.WriteString(role)
		b.WriteByte('\n')
		// Conserve un préfixe token-pour-token identique entre les tours pour L'Embaumement incrémental
		if role == "assistant" && !enableThinking && !strings.HasPrefix(m.Content, "<think>") {
			b.WriteString("<think>\n\n</think>\n\n")
		}
		b.WriteString(m.Content)
		b.WriteString("<|im_end|>\n")
	}
	if enableThinking {
		b.WriteString("<|im_start|>assistant\n")
	} else {
		// Court-circuite le bloc <think>...</think> de Qwen3/Qwen4 pour une réponse directe rapide
		b.WriteString("<|im_start|>assistant\n<think>\n\n</think>\n\n")
	}
	return b.String()
}

func (s *Server) recordMetricsAfterGen(res passeur.GenerateResult, compactMs float64, preset engine.CalibrationPreset) {
	st := s.passeur.Stats()
	totalExp := st.HotExpertHits + st.ColdExpertCPURuns
	hitRatio := 0.0
	if totalExp > 0 {
		hitRatio = float64(st.HotExpertHits) / float64(totalExp)
	}
	s.telemetry.Update(func(ts *engine.TelemetrySnapshot) {
		ts.ActivePreset = preset.ID
		ts.PowerProfile = preset.Thermal.PowerProfile
		ts.CompactDurationMs = compactMs
		ts.TTFTMs = res.TTFTMs
		ts.DecodeTokPerS = res.DecodeTokPerS
		ts.DMABubbleMs = st.LastDMABubbleMs
		ts.HotExpertHitRatio = hitRatio
		ts.HotExpertsCount = st.HotExpertsCount
		ts.PinnedExpertsCount = st.PinnedExpertsCount
		if ts.VRAMTotalMB == 0 {
			ts.VRAMUsedMB = float64(st.VRAMUsedBytes) / (1024 * 1024)
		}
		ts.VRAMBudgetMB = preset.ExpertVRAMBudgetMB
		ts.PinnedRAMMB = float64(st.PinnedRAMBytes) / (1024 * 1024)
		ts.SpeculativeAcceptRate = s.passeur.SpeculativeAcceptRate()
		ts.MarkovPrefetchHitRatio = s.passeur.MarkovHitRatio()
		ts.CoWForkCount = s.kvStore.ForkCount()
		ts.CUDAActive = st.CUDAActive != 0
		ts.AVX2Active = st.AVX2Active != 0
	})
}

func (s *Server) handleListPresets(w http.ResponseWriter, _ *http.Request) {
	pm, isAPI := s.activePresets()
	scope := "local"
	if isAPI {
		scope = "api"
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"active":  pm.Active().ID,
		"scope":   scope,
		"presets": pm.List(),
	})
}

func (s *Server) handleActivatePreset(w http.ResponseWriter, r *http.Request) {
	t0 := time.Now()
	var body struct {
		PresetID string `json:"preset_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.PresetID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "preset_id requis"})
		return
	}

	pm, isAPI := s.activePresets()
	p, err := pm.SetActive(body.PresetID)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
		return
	}

	if isAPI {
		switchMs := float64(time.Since(t0).Microseconds()) / 1000.0
		s.telemetry.Update(func(ts *engine.TelemetrySnapshot) {
			ts.ActivePreset = p.ID
			ts.PowerProfile = "api"
			ts.PresetSwitchMs = switchMs
		})
		log.Printf("[Preset][API] Activé '%s' (temp=%.2f, max_tokens=%d, switch=%.2fms)",
			p.ID, p.Sampling.Temperature, p.Thinking.MaxOutputTokens, switchMs)
		writeJSON(w, http.StatusOK, map[string]any{
			"preset":        p.ID,
			"scope":         "api",
			"switch_ms":     switchMs,
			"power_profile": "api",
		})
		return
	}

	// 1. Rechargement / création du snapshot KV/GDN (L'Embaumement)
	sysToks := s.tokenizer.Encode(p.SystemPrompt)
	_, kvHit, kvDur, _ := s.kvStore.LoadOrCreate(p.ID, p.SystemPrompt, uint32(len(sysToks)))
	if s.passeur.UsingLlamaBackend() {
		llamaKVPath := s.kvStore.SnapshotPath(p.ID) + ".llama"
		if err := s.passeur.LoadKVSnapshot(llamaKVPath); err == nil {
			kvHit = true
		} else {
			s.passeur.KVClear()
		}
	}

	// 2. Arbitrage VRAM, Threads CPU, LoRA, Grammaire GBNF & Préchauffage déterministe
	_ = s.passeur.SetVRAMBudget(p.ExpertVRAMBudgetMB)
	threads := uint32(p.Thermal.MaxCPUThreads)
	if threads == 0 {
		threads = 7
	}
	s.passeur.SetThreads(threads, 12)
	if p.Adapters.LoRAPath != "" {
		_ = s.passeur.SetLoRA(p.Adapters.LoRAPath, p.Adapters.LoRAScale)
	}
	if p.Adapters.SteeringVector != "" {
		_ = s.passeur.SetSteering(p.Adapters.SteeringVector, p.Adapters.SteeringAlpha)
	}
	if gbnfStr, _ := presets.LoadGrammar(p.ToolsAndGrammar); gbnfStr != "" {
		_ = s.passeur.SetGrammar(gbnfStr)
	}
	promoted, preheatDur, _ := s.passeur.Preheat(p.PinnedExperts, p.ExpertVRAMBudgetMB)
	log.Printf("[Preset] Activé '%s' (power=%s, threads=%d, temp=%.2f, top_p=%.2f, rep=%.2f, max_tokens=%d, experts=%d, switch=%.1fms)",
		p.ID, p.Thermal.PowerProfile, threads, p.Sampling.Temperature, p.Sampling.TopP, p.Sampling.RepeatPenalty, p.Thinking.MaxOutputTokens, promoted, float64(time.Since(t0).Microseconds())/1000.0)

	// 3. Mise à jour limites thermiques
	s.telemetry.SetThermalLimits(p.Thermal.MaxGPUTempC, p.Thermal.MaxCPUTempC)

	switchMs := float64(time.Since(t0).Microseconds()) / 1000.0
	st := s.passeur.Stats()
	s.telemetry.Update(func(ts *engine.TelemetrySnapshot) {
		ts.ActivePreset = p.ID
		ts.PowerProfile = p.Thermal.PowerProfile
		ts.PresetSwitchMs = switchMs
		ts.PreheatCycleMs = float64(preheatDur.Microseconds()) / 1000.0
		ts.HotExpertsCount = st.HotExpertsCount
		ts.PinnedExpertsCount = st.PinnedExpertsCount
		if ts.VRAMTotalMB == 0 {
			ts.VRAMUsedMB = float64(st.VRAMUsedBytes) / (1024 * 1024)
		}
		ts.VRAMBudgetMB = p.ExpertVRAMBudgetMB
	})

	writeJSON(w, http.StatusOK, map[string]any{
		"preset":           p.ID,
		"promoted_experts": promoted,
		"kv_cache_hit":     kvHit,
		"kv_load_ms":       float64(kvDur.Microseconds()) / 1000.0,
		"preheat_ms":       float64(preheatDur.Microseconds()) / 1000.0,
		"switch_ms":        switchMs,
		"power_profile":    p.Thermal.PowerProfile,
	})
}

func (s *Server) handleUpdatePreset(w http.ResponseWriter, r *http.Request) {
	var patch presets.PresetPatch
	if err := json.NewDecoder(r.Body).Decode(&patch); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "JSON invalide: " + err.Error()})
		return
	}
	pm, isAPI := s.activePresets()
	p, err := pm.UpdateActive(patch)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if !isAPI {
		threads := uint32(p.Thermal.MaxCPUThreads)
		if threads > 0 {
			s.passeur.SetThreads(threads, 8)
		}
		if p.ExpertVRAMBudgetMB > 0 {
			_ = s.passeur.SetVRAMBudget(p.ExpertVRAMBudgetMB)
		}
		s.telemetry.SetThermalLimits(p.Thermal.MaxGPUTempC, p.Thermal.MaxCPUTempC)
	}
	log.Printf("[Preset] Paramètres mis à jour sur '%s' (api=%v, threads=%d, temp=%.2f, top_p=%.2f, rep=%.2f, max_tokens=%d)",
		p.ID, isAPI, p.Thermal.MaxCPUThreads, p.Sampling.Temperature, p.Sampling.TopP, p.Sampling.RepeatPenalty, p.Thinking.MaxOutputTokens)
	writeJSON(w, http.StatusOK, map[string]any{"preset": p})
}

func (s *Server) handleCreatePreset(w http.ResponseWriter, r *http.Request) {
	var req presets.CustomPresetRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "JSON invalide: " + err.Error()})
		return
	}
	pm, isAPI := s.activePresets()
	p, err := pm.CreateCustom(req)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	log.Printf("[Preset] Preset custom créé: '%s' (%s, api=%v, threads=%d, temp=%.2f)", p.Name, p.ID, isAPI, p.Thermal.MaxCPUThreads, p.Sampling.Temperature)
	writeJSON(w, http.StatusOK, map[string]any{"preset": p})
}

func (s *Server) handleDeletePreset(w http.ResponseWriter, r *http.Request) {
	var body struct {
		PresetID string `json:"preset_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.PresetID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "preset_id requis"})
		return
	}
	pm, _ := s.activePresets()
	active, err := pm.DeleteCustom(body.PresetID)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	log.Printf("[Preset] Preset custom supprimé: '%s' (actif: %s)", body.PresetID, active)
	writeJSON(w, http.StatusOK, map[string]any{"deleted": body.PresetID, "active": active})
}

func (s *Server) handlePreheat(w http.ResponseWriter, r *http.Request) {
	var payload engine.PreheatPayload
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "JSON invalide"})
		return
	}

	var experts []uint32
	resolved := payload.Profile

	switch payload.Mode {
	case "free_text":
		experts, resolved = s.presets.ResolveFreeTextExperts(payload.Text)
	default:
		if p, ok := s.presets.Get(payload.Profile); ok {
			experts = p.PinnedExperts
			if payload.VRAMBudgetMB == 0 {
				payload.VRAMBudgetMB = p.ExpertVRAMBudgetMB
			}
		} else {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "profil inconnu: " + payload.Profile})
			return
		}
	}

	promoted, dur, err := s.passeur.Preheat(experts, payload.VRAMBudgetMB)
	if err != nil {
		writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "promoted_experts": promoted})
		return
	}

	durMs := float64(dur.Microseconds()) / 1000.0
	st := s.passeur.Stats()
	s.telemetry.Update(func(ts *engine.TelemetrySnapshot) {
		ts.PreheatCycleMs = durMs
		ts.HotExpertsCount = st.HotExpertsCount
		ts.PinnedExpertsCount = st.PinnedExpertsCount
		if ts.VRAMTotalMB == 0 {
			ts.VRAMUsedMB = float64(st.VRAMUsedBytes) / (1024 * 1024)
		}
		ts.VRAMBudgetMB = payload.VRAMBudgetMB
	})

	writeJSON(w, http.StatusOK, map[string]any{
		"mode":             payload.Mode,
		"resolved_profile": resolved,
		"promoted_experts": promoted,
		"duration_ms":      durMs,
	})
}

// handleTelemetrySSE diffuse la télémétrie en SSE : 1 Hz en activité, 0.2 Hz au repos (Section 13.2).
func (s *Server) handleTelemetrySSE(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	flusher, ok := w.(http.Flusher)
	if !ok {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "SSE non supporté"})
		return
	}

	send := func() bool {
		snap := s.telemetry.Snapshot()
		if s.passeur != nil {
			st := s.passeur.Stats()
			snap.PinnedRAMMB = float64(st.PinnedRAMBytes) / (1024 * 1024)
			snap.HotExpertsCount = st.HotExpertsCount
			snap.PinnedExpertsCount = st.PinnedExpertsCount
			snap.DMABubbleMs = st.LastDMABubbleMs
			snap.SpeculativeAcceptRate = s.passeur.SpeculativeAcceptRate()
			snap.CUDAActive = st.CUDAActive != 0 || s.passeur.UsingLlamaBackend()
			snap.AVX2Active = st.AVX2Active != 0
			snap.SillageActive = s.passeur.SillageActive()
			sOps, sSaved := s.passeur.SillageStats()
			snap.SillageOps = sOps
			snap.SillageSavedKB = float64(sSaved) / 1024.0
		}
		if snap.ActivePreset == "" && s.presets != nil {
			ap := s.presets.Active()
			snap.ActivePreset = ap.ID
			snap.PowerProfile = ap.Thermal.PowerProfile
		}
		if s.reclaimer != nil {
			rep := s.reclaimer.LastReport()
			snap.RAMReclaimedMB = rep.ReclaimedMB
			snap.ReclaimerStatus = rep.Status
		}
		b, _ := json.Marshal(snap)
		if _, err := fmt.Fprintf(w, "data: %s\n\n", b); err != nil {
			return false
		}
		flusher.Flush()
		return true
	}

	if !send() {
		return
	}

	for {
		interval := 2 * time.Second // 0.5 Hz au repos
		if s.telemetry.IsActive() {
			interval = 250 * time.Millisecond // 4 Hz live en activité
		}
		select {
		case <-r.Context().Done():
			return
		case <-time.After(interval):
			if !send() {
				return
			}
		}
	}
}

func (s *Server) handleForkBranch(w http.ResponseWriter, r *http.Request) {
	if !s.flags.ExpCoWBranching {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "CoW Branching désactivé (activer avec --exp-cow-branching)"})
		return
	}
	var body struct {
		PresetID       string `json:"preset_id"`
		ParentBranchID uint64 `json:"parent_branch_id"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	if body.PresetID == "" {
		body.PresetID = s.presets.Active().ID
	}
	b, err := s.kvStore.ForkBranch(body.PresetID, body.ParentBranchID)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"branch_id":  b.BranchID,
		"parent_id":  b.ParentID,
		"fork_count": s.kvStore.ForkCount(),
	})
}

func (s *Server) handleRoutePreset(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Prompt string `json:"prompt"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "JSON invalide"})
		return
	}
	id, ok := s.presets.MatchRouterHint(body.Prompt)
	writeJSON(w, http.StatusOK, map[string]any{
		"matched":   ok,
		"preset_id": id,
	})
}

func (s *Server) handleLogs(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	if s.logHub == nil {
		_, _ = w.Write([]byte("(aucun log capturé)\n"))
		return
	}
	_, _ = w.Write([]byte(strings.Join(s.logHub.RecentLines(), "\n") + "\n"))
}

func (s *Server) handleMetrics(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	_, _ = w.Write([]byte(s.telemetry.PrometheusFormat()))
}

func (s *Server) handleTTSVoices(w http.ResponseWriter, _ *http.Request) {
	go tts.Warmup(context.Background())
	writeJSON(w, http.StatusOK, map[string]any{
		"voices": tts.AvailableVoices(),
		"config": tts.GetConfig(),
	})
}

func (s *Server) handleTTSConfig(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Voice string `json:"voice"`
		Rate  string `json:"rate"`
		Pitch string `json:"pitch"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	cfg := tts.SetConfig(req.Voice, req.Rate, req.Pitch)
	writeJSON(w, http.StatusOK, cfg)
}

func (s *Server) handleTTS(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Text  string `json:"text"`
		Voice string `json:"voice"`
		Rate  string `json:"rate"`
		Pitch string `json:"pitch"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	audio, mime, err := tts.SynthesizeWithMIME(r.Context(), req.Text, req.Voice, req.Rate, req.Pitch)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	w.Header().Set("Content-Type", mime)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(audio)
}

func (s *Server) handleCompanionTick(w http.ResponseWriter, r *http.Request) {
	if s.companion == nil || s.telemetry.IsActive() {
		writeJSON(w, http.StatusOK, map[string]any{"speak": false, "reason": "busy"})
		return
	}
	force := r.URL.Query().Get("force") == "1"
	ctxSnap := companion.ObserveContext()
	app, title := ctxSnap.App, ctxSnap.Title
	snap := s.telemetry.Snapshot()

	var newVid companion.NewsItem
	var hasNewVid bool
	if s.news != nil && s.news.IsEnabled() {
		newVid, hasNewVid = s.news.PopNewVideo(r.Context())
	}

	react, reason := s.companion.ShouldReact(app, title, snap.GPUTempC, snap.CPUTempC, force || hasNewVid)
	if !react {
		writeJSON(w, http.StatusOK, map[string]any{"speak": false, "reason": reason})
		return
	}
	if hasNewVid {
		reason = "youtube"
	}

	voicePreset, ok := s.presets.Get("anubis_voice")
	if !ok {
		voicePreset = s.presets.Active()
	}
	voicePreset.Thinking.ThinkingBudgetTokens = 0
	voicePreset.Thinking.MaxOutputTokens = 110
	voicePreset.Sampling.Temperature = 0.80
	voicePreset.Sampling.TopP = 0.92

	recent := s.companion.RecentComments()
	avoidStr := ""
	if reason == "rebond" && len(recent) > 0 {
		avoidStr = "\nTu viens juste de dire : \"" + recent[len(recent)-1] + "\". Enchaîne naturellement avec une suite courte sans répéter l'idée."
	} else if len(recent) > 0 {
		avoidStr = "\nNe répète pas ces remarques déjà dites : " + strings.Join(recent, " | ")
	}

	now := time.Now()
	hr := now.Hour()
	period := "soirée"
	switch {
	case hr >= 5 && hr < 12:
		period = "matin"
	case hr >= 12 && hr < 14:
		period = "midi"
	case hr >= 14 && hr < 18:
		period = "après-midi"
	case hr >= 23 || hr < 5:
		period = "tard dans la nuit"
	}
	sessionMins := int(now.Sub(s.startedAt).Minutes())

	var ctxParts []string
	ctxParts = append(ctxParts, fmt.Sprintf("Moment=%s (%s), session=%d min", period, now.Format("15h04"), sessionMins))
	if app != "" {
		ctxParts = append(ctxParts, fmt.Sprintf("fenêtre active='%s' (%s)", title, app))
	}
	if len(ctxSnap.BackgroundApps) > 0 {
		ctxParts = append(ctxParts, "en arrière-plan="+strings.Join(ctxSnap.BackgroundApps, ", "))
	}
	if ctxSnap.IdleSeconds >= 90 {
		ctxParts = append(ctxParts, fmt.Sprintf("clavier/souris inactifs depuis %d s (lecture ou pause)", ctxSnap.IdleSeconds))
	}
	if ctxSnap.OnBattery && ctxSnap.BatteryPct >= 0 {
		ctxParts = append(ctxParts, fmt.Sprintf("sur batterie (%d%%)", ctxSnap.BatteryPct))
	}
	if reason == "alerte thermique" {
		ctxParts = append(ctxParts, fmt.Sprintf("ALERTE TEMPÉRATURE: CPU=%.0f°C GPU=%.0f°C", snap.CPUTempC, snap.GPUTempC))
	}

	angles := []string{
		"Réagis brièvement à ce qu'il fait dans sa fenêtre active, en une affirmation posée sans question.",
		"Mentionne discrètement une des applications en arrière-plan (musique, navigateur, chat, etc.) avec humour ou complicité, sans question.",
		"Fais une remarque naturelle sur le moment de la journée ou la durée de la session (conseil pause, café, eau ou rythme), sans blague lourde.",
		"Si l'utilisateur est inactif, réagis comme s'il lisait ou rêvassait ; sinon, donne un mini conseil pratique et direct.",
		"Dis une pensée spontanée d'ami (cinéma, musique, café, météo mentale, petite anecdote) SANS parler de son écran ni poser de question.",
		"Lance une courte boutade ou remarque pince-sans-rire sur son activité actuelle, en une phrase affirmative.",
		"Montre-toi curieux et pose une vraie question courte et naturelle sur son projet ou sa session.",
		"Fais un commentaire sobre, chaleureux et encourageant sur son avancée, sans sarcasme ni question.",
		"Si le PC est sur batterie, glisse un mot dessus ; sinon commente le contraste entre ses différentes applis ouvertes.",
		"Partage une courte réflexion un peu philosophique ou décalée sur le travail devant un écran, sans question.",
	}
	angle := angles[int(now.UnixNano()/1000)%len(angles)]
	switch r.URL.Query().Get("skin") {
	case "cyber":
		angle += " Style: jargon tech/cyber vif et moderne."
	case "ombre":
		angle += " Style: mystérieux, calme et énigmatique comme un spectre."
	case "solaire":
		angle += " Style: royal, majestueux et un brin théâtral comme un pharaon solaire."
	case "momie":
		angle += " Style: vieille momie un peu grognon et fatiguée, mais attachante."
	}
	if hasNewVid {
		ctxParts = append(ctxParts, fmt.Sprintf("nouvelle vidéo YouTube : chaîne='%s', titre='%s'", newVid.Author, newVid.Title))
		angle = fmt.Sprintf("Annonce tout de suite et naturellement que %s vient de sortir une nouvelle vidéo intitulée '%s', avec un mini commentaire spontané, sans poser de question.", newVid.Author, newVid.Title)
	} else if s.news != nil && s.news.IsEnabled() && (force || (now.UnixNano()/1000)%3 == 0) {
		if item, ok := s.news.PickHeadline(r.Context()); ok {
			ctxParts = append(ctxParts, fmt.Sprintf("actu du jour [%s]='%s'", item.Source, item.Title))
			angle = "Commente brièvement et naturellement cette actualité du jour comme un pote qui vient de la lire, sans poser de question."
		}
	}

	userObs := fmt.Sprintf(
		"Signaux PC : %s.%s\nStyle attendu : %s\n"+
			"Fais un seul commentaire spontané (1 à 2 phrases courtes, max 24 mots), familier et naturel. "+
			"Ne finis PAS par une question sauf si le style demandé le précise. NE PARLE PAS de température, processeur, carte graphique ou PowerShell (sauf alerte critique). Français pur, sans guillemets.",
		strings.Join(ctxParts, " | "), avoidStr, angle,
	)
	msgs := []balance.Message{
		{Role: "system", Content: voicePreset.SystemPrompt},
		{Role: "user", Content: userObs},
	}
	var rawTxt string
	if s.providers != nil {
		if extProv, useExt := s.providers.Active(); useExt {
			txtOut, extErr := s.generateExternalText(r.Context(), extProv, voicePreset, msgs, 140)
			if extErr != nil {
				writeJSON(w, http.StatusOK, map[string]any{"speak": false, "reason": extErr.Error()})
				return
			}
			rawTxt = txtOut
		}
	}
	if rawTxt == "" {
		if !s.passeur.UsingLlamaBackend() {
			writeJSON(w, http.StatusOK, map[string]any{"speak": false, "reason": "local_model_not_loaded"})
			return
		}
		formatted := s.formatPrompt(msgs, false)
		toks := s.tokenizer.Encode(formatted)

		s.telemetry.SetActive(true)
		res, err := s.passeur.GenerateStream(r.Context(), toks, formatted, voicePreset, 110, nil)
		s.telemetry.SetActive(false)
		if err != nil {
			writeJSON(w, http.StatusOK, map[string]any{"speak": false, "reason": err.Error()})
			return
		}
		rawTxt = res.Text
	}

	txt := rawTxt
	if idx := strings.LastIndex(txt, "</think>"); idx != -1 {
		txt = txt[idx+len("</think>"):]
	}
	txt = strings.Trim(strings.TrimSpace(txt), `"'«»`)
	if txt == "" {
		writeJSON(w, http.StatusOK, map[string]any{"speak": false, "reason": "empty"})
		return
	}

	s.companion.Record(app, title, txt)
	log.Printf("[Companion] app=%s reason=%s -> %q", app, reason, txt)
	writeJSON(w, http.StatusOK, map[string]any{
		"speak":  true,
		"text":   txt,
		"app":    app,
		"title":  title,
		"reason": reason,
	})
}

func (s *Server) executeAgentTool(ctx context.Context, tc agent.ToolCall, allowed []string, requireConfirm bool) string {
	approved := false
	if requireConfirm && s.agentRunner.NeedsApproval(tc) {
		if !s.agentRunner.RequestApproval(ctx, tc) {
			return "Action refusée par l'utilisateur."
		}
		approved = true
	}
	return s.agentRunner.ExecuteApproved(ctx, tc, allowed, approved)
}

func (s *Server) handleAgentPending(w http.ResponseWriter, _ *http.Request) {
	if s.agentRunner == nil {
		writeJSON(w, http.StatusOK, map[string]any{"pending": []any{}})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"pending": s.agentRunner.ListPending()})
}

func (s *Server) handleAgentApprove(w http.ResponseWriter, r *http.Request) {
	if s.agentRunner == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "agent indisponible"})
		return
	}
	var req struct {
		ID    string `json:"id"`
		Allow bool   `json:"allow"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	ok := s.agentRunner.ResolveApproval(req.ID, req.Allow)
	writeJSON(w, http.StatusOK, map[string]any{"resolved": ok})
}

func (s *Server) handleCompanionNet(w http.ResponseWriter, r *http.Request) {
	if s.news == nil {
		writeJSON(w, http.StatusOK, map[string]any{"enabled": false, "sources": []string{}})
		return
	}
	if r.Method == http.MethodPost {
		var req struct {
			Enabled *bool    `json:"enabled"`
			Sources []string `json:"sources"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if req.Enabled != nil {
			s.news.SetEnabled(*req.Enabled)
			log.Printf("[Companion][Net] accès actualités web = %v", *req.Enabled)
		}
		if req.Sources != nil {
			saved := s.news.SetSources(req.Sources)
			log.Printf("[Companion][Net] %d sources configurées", len(saved))
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"enabled": s.news.IsEnabled(),
		"sources": s.news.Sources(),
	})
}

func (s *Server) handleCompanionWidget(w http.ResponseWriter, r *http.Request) {
	if s.widget == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "widget indisponible"})
		return
	}
	if r.Method == http.MethodGet {
		writeJSON(w, http.StatusOK, map[string]any{"running": s.widget.IsRunning()})
		return
	}
	if s.widget.IsRunning() {
		s.widget.Close()
		writeJSON(w, http.StatusOK, map[string]any{"status": "closed", "running": false})
		return
	}
	host := r.Host
	if host == "" {
		host = s.listenAddr
	}
	if strings.HasPrefix(host, ":") {
		host = "127.0.0.1" + host
	}
	if err := s.widget.Launch("http://" + host); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "launched", "running": true})
}

func (s *Server) handleUI(w http.ResponseWriter, _ *http.Request) {
	if !s.flags.EnableUI {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "UI désactivée (activer avec --enable-ui)"})
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(ui.IndexHTML)
}

func (s *Server) chatsDir() string {
	return filepath.Join(".anubis_data", "chats")
}

type savedChat struct {
	ID        string            `json:"id"`
	Title       string            `json:"title"`
	CustomTitle bool              `json:"custom_title,omitempty"`
	PresetID    string            `json:"preset_id"`
	UpdatedAt   string            `json:"updated_at"`
	Messages    []balance.Message `json:"messages"`
}

func sanitizeChatID(raw string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(raw)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func (s *Server) handleListChats(w http.ResponseWriter, _ *http.Request) {
	dir := s.chatsDir()
	entries, err := os.ReadDir(dir)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"chats": []any{}})
		return
	}
	type chatMeta struct {
		ID        string `json:"id"`
		Title     string `json:"title"`
		PresetID  string `json:"preset_id"`
		UpdatedAt string `json:"updated_at"`
		Count     int    `json:"count"`
	}
	var out []chatMeta
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		var sc savedChat
		if json.Unmarshal(raw, &sc) == nil && sc.ID != "" {
			out = append(out, chatMeta{
				ID:        sc.ID,
				Title:     sc.Title,
				PresetID:  sc.PresetID,
				UpdatedAt: sc.UpdatedAt,
				Count:     len(sc.Messages),
			})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UpdatedAt > out[j].UpdatedAt })
	writeJSON(w, http.StatusOK, map[string]any{"chats": out})
}

func truncateRunes(s string, max int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= max {
		return string(r)
	}
	return strings.TrimSpace(string(r[:max])) + "..."
}

func deriveChatTitle(msgs []balance.Message, fallback string) string {
	var userText, assistText string
	for _, m := range msgs {
		if m.Role == "user" && userText == "" && strings.TrimSpace(m.Content) != "" {
			userText = strings.TrimSpace(m.Content)
		}
		if m.Role == "assistant" && assistText == "" && strings.TrimSpace(m.Content) != "" {
			assistText = strings.TrimSpace(m.Content)
		}
	}
	// Nettoie un éventuel bloc <think>...</think>
	if idx := strings.Index(assistText, "</think>"); idx != -1 {
		assistText = strings.TrimSpace(assistText[idx+8:])
	} else if strings.HasPrefix(assistText, "<think>") {
		assistText = ""
	}

	if assistText != "" {
		for _, ln := range strings.Split(assistText, "\n") {
			t := strings.TrimSpace(ln)
			if t == "" || strings.HasPrefix(t, "```") {
				continue
			}
			// Titre Markdown (# Titre) ou gras (**Titre**)
			if strings.HasPrefix(t, "#") {
				clean := strings.TrimSpace(strings.TrimLeft(t, "#"))
				clean = strings.Trim(clean, "*_")
				if clean != "" {
					return truncateRunes(clean, 48)
				}
			}
			if strings.HasPrefix(t, "**") && strings.HasSuffix(t, "**") && len(t) > 4 {
				return truncateRunes(strings.Trim(t, "*"), 48)
			}
			break
		}
		// Si la demande utilisateur est courte/générique (ex: "raconte une histoire"), résume depuis la réponse
		if len(strings.Fields(userText)) <= 4 {
			for _, ln := range strings.Split(assistText, "\n") {
				t := strings.TrimSpace(ln)
				if t == "" || strings.HasPrefix(t, "```") {
					continue
				}
				t = strings.Trim(t, "*_# ")
				if dot := strings.IndexAny(t, ".!?"); dot > 8 && dot < 54 {
					t = t[:dot]
				}
				if t != "" {
					return truncateRunes(t, 48)
				}
			}
		}
	}
	if userText != "" {
		return truncateRunes(userText, 48)
	}
	return fallback
}

func (s *Server) handleSaveChat(w http.ResponseWriter, r *http.Request) {
	var sc savedChat
	if err := json.NewDecoder(r.Body).Decode(&sc); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "JSON invalide"})
		return
	}
	id := sanitizeChatID(sc.ID)
	if id == "" {
		id = fmt.Sprintf("chat_%d", time.Now().Unix())
	}
	sc.ID = id
	path := filepath.Join(s.chatsDir(), id+".json")
	if strings.TrimSpace(sc.Title) == "" {
		if rawPrev, err := os.ReadFile(path); err == nil {
			var prev savedChat
			if json.Unmarshal(rawPrev, &prev) == nil && prev.CustomTitle && strings.TrimSpace(prev.Title) != "" {
				sc.Title = prev.Title
				sc.CustomTitle = true
			}
		}
	}
	if strings.TrimSpace(sc.Title) == "" {
		sc.Title = deriveChatTitle(sc.Messages, id)
	}
	sc.UpdatedAt = time.Now().Format(time.RFC3339)
	_ = os.MkdirAll(s.chatsDir(), 0o755)
	data, _ := json.MarshalIndent(sc, "", "  ")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": sc.ID, "title": sc.Title, "updated_at": sc.UpdatedAt})
}

func (s *Server) handleLoadChat(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "JSON invalide"})
		return
	}
	id := sanitizeChatID(body.ID)
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "id invalide"})
		return
	}
	raw, err := os.ReadFile(filepath.Join(s.chatsDir(), id+".json"))
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "conversation introuvable"})
		return
	}
	var sc savedChat
	if err := json.Unmarshal(raw, &sc); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, sc)
}

func (s *Server) handleRenameChat(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID    string `json:"id"`
		Title string `json:"title"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "JSON invalide"})
		return
	}
	id := sanitizeChatID(body.ID)
	title := strings.TrimSpace(body.Title)
	if id == "" || title == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "id et title requis"})
		return
	}
	path := filepath.Join(s.chatsDir(), id+".json")
	raw, err := os.ReadFile(path)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "conversation introuvable"})
		return
	}
	var sc savedChat
	if err := json.Unmarshal(raw, &sc); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	sc.Title = title
	sc.CustomTitle = true
	sc.UpdatedAt = time.Now().Format(time.RFC3339)
	data, _ := json.MarshalIndent(sc, "", "  ")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": sc.ID, "title": sc.Title, "updated_at": sc.UpdatedAt})
}

func (s *Server) handleDeleteChat(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "JSON invalide"})
		return
	}
	id := sanitizeChatID(body.ID)
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "id invalide"})
		return
	}
	_ = os.Remove(filepath.Join(s.chatsDir(), id+".json"))
	writeJSON(w, http.StatusOK, map[string]any{"deleted": id})
}

func (s *Server) handleAgentDir(w http.ResponseWriter, r *http.Request) {
	if s.agentRunner == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "agentRunner absent"})
		return
	}
	if r.Method == http.MethodGet {
		writeJSON(w, http.StatusOK, map[string]any{"dir": s.agentRunner.WorkDir()})
		return
	}
	var body struct {
		Dir string `json:"dir"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "JSON invalide"})
		return
	}
	if err := s.agentRunner.SetWorkDir(body.Dir); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	log.Printf("[Agent] Répertoire de travail mis à jour: %s", s.agentRunner.WorkDir())
	writeJSON(w, http.StatusOK, map[string]any{"dir": s.agentRunner.WorkDir()})
}

func (s *Server) handleQuickBench(w http.ResponseWriter, r *http.Request) {
	p := s.presets.Active()
	prompt := p.SystemPrompt + "\n\nUser: Écris une fonction quicksort en Go.\nAssistant:"
	res, err := s.passeur.GenerateStream(r.Context(), s.tokenizer.Encode(prompt), prompt, p, 96, nil)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	sOps, sSaved := s.passeur.SillageStats()
	writeJSON(w, http.StatusOK, map[string]any{
		"preset":      p.ID,
		"out_toks":    res.OutputTokens,
		"ttft_ms":     res.TTFTMs,
		"tok_per_s":   res.DecodeTokPerS,
		"sillage_ops": sOps,
		"saved_kb":    float64(sSaved) / 1024.0,
	})
}

var (
	reScriptStyle = regexp.MustCompile(`(?is)<(script|style|noscript)[^>]*>.*?</(script|style|noscript)>`)
	reHTMLTags    = regexp.MustCompile(`(?s)<[^>]+>`)
	reTitleTag    = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
	reMultiSpace  = regexp.MustCompile(`\s{2,}`)
)

func fetchURLReadable(ctx context.Context, rawURL string) (title, text string, err error) {
	if !strings.HasPrefix(rawURL, "http://") && !strings.HasPrefix(rawURL, "https://") {
		return "", "", fmt.Errorf("URL doit commencer par http:// ou https://")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", "", err
	}
	req.Header.Set("User-Agent", "Anubis/1.0")
	resp, err := (&http.Client{Timeout: 8 * time.Second}).Do(req)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
	if err != nil {
		return "", "", err
	}
	html := string(body)
	if m := reTitleTag.FindStringSubmatch(html); len(m) > 1 {
		title = strings.TrimSpace(reMultiSpace.ReplaceAllString(reHTMLTags.ReplaceAllString(m[1], " "), " "))
	}
	clean := reScriptStyle.ReplaceAllString(html, " ")
	clean = reHTMLTags.ReplaceAllString(clean, " ")
	clean = strings.TrimSpace(reMultiSpace.ReplaceAllString(clean, " "))
	if len(clean) > 6000 {
		clean = clean[:6000] + "..."
	}
	return title, clean, nil
}

func (s *Server) handleFetchURL(w http.ResponseWriter, r *http.Request) {
	var body struct {
		URL string `json:"url"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || strings.TrimSpace(body.URL) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "url requise"})
		return
	}
	title, text, err := fetchURLReadable(r.Context(), strings.TrimSpace(body.URL))
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"url":   strings.TrimSpace(body.URL),
		"title": title,
		"text":  text,
	})
}

func (s *Server) handleListProviders(w http.ResponseWriter, _ *http.Request) {
	if s.providers == nil {
		writeJSON(w, http.StatusOK, map[string]any{"active": "local", "providers": []any{}})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"active":    s.providers.ActiveID(),
		"providers": s.providers.List(),
	})
}

func (s *Server) handleSaveProvider(w http.ResponseWriter, r *http.Request) {
	var p providers.ExternalProvider
	if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "JSON invalide: " + err.Error()})
		return
	}
	pub, err := s.providers.Upsert(p)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	log.Printf("[Provider] Connexion API enregistrée: %s (%s · %s)", pub.Name, pub.Kind, pub.Model)
	writeJSON(w, http.StatusOK, map[string]any{"provider": pub})
}

func (s *Server) handleDeleteProvider(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.ID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "id requis"})
		return
	}
	s.providers.Delete(body.ID)
	writeJSON(w, http.StatusOK, map[string]any{"deleted": body.ID, "active": s.providers.ActiveID()})
}

func (s *Server) handleActivateProvider(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "JSON invalide"})
		return
	}
	if err := s.providers.SetActive(body.ID); err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
		return
	}
	if (body.ID == "" || body.ID == "local") && s.passeur != nil && !s.passeur.UsingLlamaBackend() && s.passeur.ModelPath() != "" {
		if err := s.passeur.EnsureModelLoaded(); err != nil {
			log.Printf("[Passeur] Échec chargement différé sur bascule local: %v", err)
		} else if s.flags.EnablePreheat && !s.flags.MVPMode {
			p := s.presets.Active()
			_, _, _ = s.passeur.Preheat(p.PinnedExperts, p.ExpertVRAMBudgetMB)
		}
	} else if body.ID != "" && body.ID != "local" && s.passeur != nil && s.passeur.UsingLlamaBackend() {
		s.passeur.UnloadModel()
	}
	pm, _ := s.activePresets()
	s.telemetry.Update(func(ts *engine.TelemetrySnapshot) {
		ts.ActivePreset = pm.Active().ID
	})
	log.Printf("[Provider] Moteur actif basculé vers: %s (preset=%s)", s.providers.ActiveID(), pm.Active().ID)
	writeJSON(w, http.StatusOK, map[string]any{"active": s.providers.ActiveID(), "preset": pm.Active().ID})
}

func (s *Server) generateExternalText(ctx context.Context, prov providers.ExternalProvider, preset engine.CalibrationPreset, msgs []balance.Message, maxTok int) (string, error) {
	if prov.APIKey == "" {
		return "", fmt.Errorf("clé API manquante pour %s", prov.Name)
	}
	type extMsg struct {
		Role    string `json:"role"`
		Content string `json:"content"`
	}
	outMsgs := make([]extMsg, 0, len(msgs))
	for _, m := range msgs {
		outMsgs = append(outMsgs, extMsg{Role: m.Role, Content: m.Content})
	}
	if maxTok <= 0 {
		maxTok = 256
	}
	payload := map[string]any{
		"model":       prov.Model,
		"messages":    outMsgs,
		"stream":      false,
		"temperature": preset.Sampling.Temperature,
		"max_tokens":  maxTok,
	}
	if prov.Kind == "openrouter" {
		payload["reasoning"] = map[string]any{"effort": "minimal"}
	} else if prov.Kind == "mistral" {
		payload["reasoning_effort"] = "low"
	}
	bodyBytes, _ := json.Marshal(payload)
	endpoint := strings.TrimRight(prov.BaseURL, "/") + "/chat/completions"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+prov.APIKey)
	if prov.Kind == "openrouter" {
		req.Header.Set("HTTP-Referer", "http://127.0.0.1:8080")
		req.Header.Set("X-Title", "Anubis")
	}
	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	if resp.StatusCode >= 400 {
		return "", fmt.Errorf("%s (%d): %s", prov.Name, resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var parsed struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return "", err
	}
	if len(parsed.Choices) == 0 {
		return "", fmt.Errorf("réponse vide")
	}
	return parsed.Choices[0].Message.Content, nil
}

func (s *Server) proxyExternalChat(w http.ResponseWriter, r *http.Request, prov providers.ExternalProvider, preset engine.CalibrationPreset, req chatCompletionReq, sysContent string) {
	if prov.APIKey == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "clé API manquante pour " + prov.Name})
		return
	}

	type extToolCall struct {
		ID       string `json:"id"`
		Type     string `json:"type"`
		Function struct {
			Name      string `json:"name"`
			Arguments string `json:"arguments"`
		} `json:"function"`
	}
	type extMsg struct {
		Role       string        `json:"role"`
		Content    any           `json:"content,omitempty"`
		ToolCalls  []extToolCall `json:"tool_calls,omitempty"`
		ToolCallID string        `json:"tool_call_id,omitempty"`
	}
	outMsgs := make([]extMsg, 0, len(req.Messages)+1)
	if sysContent != "" {
		outMsgs = append(outMsgs, extMsg{Role: "system", Content: sysContent})
	}
	for _, m := range req.Messages {
		// Support multimodal image_url vers OpenRouter / Gemini / OpenAI si des images sont jointes
		var parts []map[string]any
		hasImage := false
		for _, att := range m.Attachments {
			if att.Type == "image" && att.DataURL != "" {
				hasImage = true
				parts = append(parts, map[string]any{
					"type":      "image_url",
					"image_url": map[string]string{"url": att.DataURL},
				})
			}
		}
		if hasImage {
			parts = append([]map[string]any{{"type": "text", "text": m.Content}}, parts...)
			outMsgs = append(outMsgs, extMsg{Role: m.Role, Content: parts})
		} else {
			outMsgs = append(outMsgs, extMsg{Role: m.Role, Content: m.Content})
		}
	}

	maxTok := req.MaxTokens
	if maxTok <= 0 {
		maxTok = preset.Thinking.MaxOutputTokens
		if maxTok < 16384 {
			maxTok = 16384
		}
	}
	temp := preset.Sampling.Temperature
	if req.Temperature != nil {
		temp = *req.Temperature
	}

	payload := map[string]any{
		"model":       prov.Model,
		"messages":    outMsgs,
		"stream":      req.Stream,
		"temperature": temp,
	}
	if maxTok > 0 {
		payload["max_tokens"] = maxTok
	}
	if req.Stream {
		payload["stream_options"] = map[string]any{"include_usage": true}
	}
	effort := strings.ToLower(strings.TrimSpace(req.ReasoningEffort))
	if effort == "" || effort == "auto" {
		if !req.EnableThinking {
			if prov.Kind == "openrouter" {
				effort = "minimal"
			} else if prov.Kind == "mistral" {
				effort = "low"
			}
		}
	}
	if effort != "" && effort != "auto" {
		if prov.Kind == "openrouter" {
			payload["reasoning"] = map[string]any{"effort": effort}
		} else {
			payload["reasoning_effort"] = effort
		}
	}
	if req.AgentMode && s.agentRunner != nil {
		tools := s.agentRunner.OpenAITools(preset.ToolsAndGrammar.AllowedTools, req.RequireConfirm || s.agentRunner.AllowExec())
		if len(tools) > 0 {
			payload["tools"] = tools
			payload["tool_choice"] = "auto"
		}
	}

	doRequest := func(p map[string]any) (*http.Response, error) {
		bodyBytes, _ := json.Marshal(p)
		endpoint := strings.TrimRight(prov.BaseURL, "/") + "/chat/completions"
		log.Printf("[Provider][REQ] %s (%s) -> %s (model=%s, preset=%s, temp=%.2f, max_tok=%d, stream=%v, msgs=%d)",
			prov.Name, prov.Kind, endpoint, prov.Model, preset.ID, temp, maxTok, req.Stream, len(outMsgs))
		upReq, err := http.NewRequestWithContext(r.Context(), http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
		if err != nil {
			return nil, err
		}
		upReq.Header.Set("Content-Type", "application/json")
		upReq.Header.Set("Authorization", "Bearer "+prov.APIKey)
		if prov.Kind == "openrouter" {
			upReq.Header.Set("HTTP-Referer", "http://127.0.0.1:8080")
			upReq.Header.Set("X-Title", "Anubis")
		}
		return (&http.Client{Timeout: 120 * time.Second}).Do(upReq)
	}

	t0 := time.Now()
	resp, err := doRequest(payload)
	if err != nil {
		log.Printf("[Provider][ERR] Réseau %s: %v", prov.Name, err)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	if resp.StatusCode == http.StatusBadRequest {
		errRaw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		resp.Body.Close()
		lowErr := strings.ToLower(string(errRaw))
		if strings.Contains(lowErr, "reasoning") || strings.Contains(lowErr, "effort") || strings.Contains(lowErr, "stream_options") {
			delete(payload, "reasoning")
			delete(payload, "reasoning_effort")
			delete(payload, "stream_options")
			log.Printf("[Provider][RETRY] %s sans paramètres optionnels rejetés", prov.Name)
			resp, err = doRequest(payload)
			if err != nil {
				writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
				return
			}
		} else {
			errMsg := strings.TrimSpace(string(errRaw))
			log.Printf("[Provider][ERR] %s HTTP 400: %s", prov.Name, errMsg)
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": fmt.Sprintf("%s (400): %s", prov.Name, errMsg)})
			return
		}
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		errRaw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		errMsg := strings.TrimSpace(string(errRaw))
		log.Printf("[Provider][ERR] %s HTTP %d: %s", prov.Name, resp.StatusCode, errMsg)
		writeJSON(w, resp.StatusCode, map[string]string{"error": fmt.Sprintf("%s (%d): %s", prov.Name, resp.StatusCode, errMsg)})
		return
	}

	if !req.Stream {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		n, _ := io.Copy(w, resp.Body)
		log.Printf("[Provider][OK] %s HTTP %d bytes=%d dur=%s", prov.Name, resp.StatusCode, n, time.Since(t0).Round(time.Millisecond))
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	flusher, _ := w.(http.Flusher)

	hasTools := req.AgentMode && s.agentRunner != nil
	maxSteps := 1
	if hasTools {
		maxSteps = s.agentRunner.MaxSteps()
	}

	var totalBytes int
	firstChunk := true
	for step := 0; step < maxSteps; step++ {
		if step > 0 {
			payload["messages"] = outMsgs
			resp, err = doRequest(payload)
			if err != nil {
				_, _ = fmt.Fprintf(w, "data: {\"error\":%q}\n\n", err.Error())
				if flusher != nil {
					flusher.Flush()
				}
				return
			}
			if resp.StatusCode >= 400 {
				errRaw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
				resp.Body.Close()
				_, _ = fmt.Fprintf(w, "data: {\"error\":%q}\n\n", strings.TrimSpace(string(errRaw)))
				if flusher != nil {
					flusher.Flush()
				}
				return
			}
		}

		reader := bufio.NewReaderSize(resp.Body, 4096)
		var stepText strings.Builder
		tcMap := make(map[int]*extToolCall)
		var tcOrder []int

		for {
			line, rErr := reader.ReadBytes('\n')
			if len(line) > 0 {
				if firstChunk {
					firstChunk = false
					log.Printf("[Provider][TTFT] %s first_byte=%s", prov.Name, time.Since(t0).Round(time.Millisecond))
				}
				totalBytes += len(line)
				trimmed := strings.TrimSpace(string(line))
				if hasTools && strings.HasPrefix(trimmed, "data:") {
					pl := strings.TrimSpace(strings.TrimPrefix(trimmed, "data:"))
					if pl == "[DONE]" {
						if rErr != nil {
							break
						}
						continue
					}
					var chunk struct {
						Choices []struct {
							Delta struct {
								Content   string `json:"content"`
								ToolCalls []struct {
									Index    int    `json:"index"`
									ID       string `json:"id"`
									Type     string `json:"type"`
									Function struct {
										Name      string `json:"name"`
										Arguments string `json:"arguments"`
									} `json:"function"`
								} `json:"tool_calls"`
							} `json:"delta"`
						} `json:"choices"`
					}
					if json.Unmarshal([]byte(pl), &chunk) == nil && len(chunk.Choices) > 0 {
						d := chunk.Choices[0].Delta
						if d.Content != "" {
							stepText.WriteString(d.Content)
						}
						for _, tcDelta := range d.ToolCalls {
							cur, ok := tcMap[tcDelta.Index]
							if !ok {
								cur = &extToolCall{ID: tcDelta.ID, Type: "function"}
								tcMap[tcDelta.Index] = cur
								tcOrder = append(tcOrder, tcDelta.Index)
							}
							if tcDelta.ID != "" {
								cur.ID = tcDelta.ID
							}
							if tcDelta.Function.Name != "" {
								cur.Function.Name += tcDelta.Function.Name
							}
							if tcDelta.Function.Arguments != "" {
								cur.Function.Arguments += tcDelta.Function.Arguments
							}
						}
						if len(d.ToolCalls) > 0 && d.Content == "" {
							if rErr != nil {
								break
							}
							continue
						}
					}
				}
				_, _ = w.Write(line)
				if flusher != nil {
					flusher.Flush()
				}
			}
			if rErr != nil {
				break
			}
		}
		resp.Body.Close()

		if !hasTools || len(tcOrder) == 0 {
			if hasTools {
				_, _ = fmt.Fprintf(w, "data: [DONE]\n\n")
				if flusher != nil {
					flusher.Flush()
				}
			}
			break
		}

		sort.Ints(tcOrder)
		var callList []extToolCall
		for _, idx := range tcOrder {
			callList = append(callList, *tcMap[idx])
		}
		outMsgs = append(outMsgs, extMsg{
			Role:      "assistant",
			Content:   stepText.String(),
			ToolCalls: callList,
		})
		for _, call := range callList {
			var argsMap map[string]any
			_ = json.Unmarshal([]byte(call.Function.Arguments), &argsMap)
			tc := agent.ToolCall{Name: call.Function.Name, Arguments: argsMap}
			toolOut := s.executeAgentTool(r.Context(), tc, preset.ToolsAndGrammar.AllowedTools, req.RequireConfirm || s.agentRunner.AllowExec())
			trace := fmt.Sprintf("\n> **[Agent · `%s`]**\n", call.Function.Name)
			chunkBytes, _ := json.Marshal(map[string]any{
				"choices": []map[string]any{{"delta": map[string]any{"content": trace}}},
			})
			_, _ = fmt.Fprintf(w, "data: %s\n\n", chunkBytes)
			if flusher != nil {
				flusher.Flush()
			}
			log.Printf("[Agent][API] step=%d tool=%s len=%d", step+1, call.Function.Name, len(toolOut))
			outMsgs = append(outMsgs, extMsg{
				Role:       "tool",
				ToolCallID: call.ID,
				Content:    toolOut,
			})
		}
	}
	if flusher != nil {
		flusher.Flush()
	}
	log.Printf("[Provider][OK] %s HTTP %d stream_bytes=%d dur=%s", prov.Name, resp.StatusCode, totalBytes, time.Since(t0).Round(time.Millisecond))
}

type localModelEntry struct {
	Name   string  `json:"name"`
	Path   string  `json:"path"`
	SizeGB float64 `json:"size_gb"`
}

var shardSuffixRe = regexp.MustCompile(`-(\d{5})-of-(\d{5})\.gguf$`)

func scanLocalGGUFModels(currentPath string) []localModelEntry {
	roots := make([]string, 0, 8)
	seenRoot := make(map[string]bool)
	addRoot := func(p string) {
		if p == "" {
			return
		}
		abs, err := filepath.Abs(p)
		if err != nil {
			return
		}
		low := strings.ToLower(abs)
		if seenRoot[low] {
			return
		}
		if st, err := os.Stat(abs); err == nil && st.IsDir() {
			seenRoot[low] = true
			roots = append(roots, abs)
		}
	}

	if currentPath != "" {
		dir := filepath.Dir(currentPath)
		addRoot(dir)
		addRoot(filepath.Dir(dir))
	}
	if home, err := os.UserHomeDir(); err == nil {
		addRoot(filepath.Join(home, "Documents"))
		addRoot(filepath.Join(home, "Models"))
		addRoot(filepath.Join(home, "Downloads"))
		addRoot(filepath.Join(home, ".lmstudio", "models"))
		addRoot(filepath.Join(home, ".cache", "lm-studio", "models"))
	}
	addRoot(".")

	seenPath := make(map[string]bool)
	var out []localModelEntry
	var walk func(dir string, depth int)
	walk = func(dir string, depth int) {
		if depth > 3 {
			return
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		for _, e := range entries {
			full := filepath.Join(dir, e.Name())
			if e.IsDir() {
				if strings.HasPrefix(e.Name(), ".") || strings.EqualFold(e.Name(), "node_modules") {
					continue
				}
				walk(full, depth+1)
				continue
			}
			low := strings.ToLower(e.Name())
			if !strings.HasSuffix(low, ".gguf") {
				continue
			}
			// Pour les modèles multi-shards, ne lister que le premier shard (-00001-of-XXXXX.gguf)
			if m := shardSuffixRe.FindStringSubmatch(low); len(m) == 3 && m[1] != "00001" {
				continue
			}
			abs, err := filepath.Abs(full)
			if err != nil {
				abs = full
			}
			key := strings.ToLower(abs)
			if seenPath[key] {
				continue
			}
			seenPath[key] = true
			var sizeGB float64
			if info, err := e.Info(); err == nil {
				sizeGB = float64(info.Size()) / (1024 * 1024 * 1024)
			}
			out = append(out, localModelEntry{
				Name:   e.Name(),
				Path:   abs,
				SizeGB: sizeGB,
			})
		}
	}
	for _, r := range roots {
		walk(r, 0)
	}
	sort.Slice(out, func(i, j int) bool {
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out
}

func (s *Server) handleListLocalModels(w http.ResponseWriter, r *http.Request) {
	curPath := ""
	if s.passeur != nil {
		curPath = s.passeur.ModelPath()
	}
	models := scanLocalGGUFModels(curPath)
	writeJSON(w, http.StatusOK, map[string]any{
		"current":      s.modelName,
		"current_path": curPath,
		"models":       models,
	})
}

func (s *Server) handleSwitchLocalModel(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Path string `json:"path"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || strings.TrimSpace(body.Path) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "chemin path requis"})
		return
	}
	if s.passeur == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "Passeur indisponible"})
		return
	}
	if err := s.passeur.SwitchModel(body.Path); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	s.modelName = filepath.Base(body.Path)
	if s.flags.EnablePreheat && !s.flags.MVPMode {
		p := s.presets.Active()
		_, _, _ = s.passeur.Preheat(p.PinnedExperts, p.ExpertVRAMBudgetMB)
	}
	if s.providers != nil {
		_ = s.providers.SetActive("local")
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":    true,
		"model": s.modelName,
		"path":  body.Path,
	})
}

func (s *Server) handleListProviderModels(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ProviderID string `json:"provider_id"`
		BaseURL    string `json:"base_url"`
		APIKey     string `json:"api_key"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "JSON invalide"})
		return
	}
	baseURL := strings.TrimSpace(body.BaseURL)
	apiKey := strings.TrimSpace(body.APIKey)
	if body.ProviderID != "" && s.providers != nil {
		if p, ok := s.providers.Get(body.ProviderID); ok {
			if baseURL == "" {
				baseURL = p.BaseURL
			}
			if apiKey == "" {
				apiKey = p.APIKey
			}
		}
	}
	if baseURL == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "base_url requis"})
		return
	}
	endpoint := strings.TrimRight(baseURL, "/") + "/models"
	upReq, err := http.NewRequestWithContext(r.Context(), http.MethodGet, endpoint, nil)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if apiKey != "" {
		upReq.Header.Set("Authorization", "Bearer "+apiKey)
	}
	resp, err := (&http.Client{Timeout: 15 * time.Second}).Do(upReq)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024))
	if resp.StatusCode >= 400 {
		writeJSON(w, resp.StatusCode, map[string]string{"error": fmt.Sprintf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))})
		return
	}
	var parsed struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "réponse /models invalide"})
		return
	}
	models := make([]string, 0, len(parsed.Data))
	for _, m := range parsed.Data {
		if m.ID != "" {
			models = append(models, m.ID)
		}
	}
	sort.Strings(models)
	writeJSON(w, http.StatusOK, map[string]any{"models": models, "count": len(models)})
}

func (s *Server) handleGetLocalTune(w http.ResponseWriter, _ *http.Request) {
	if s.passeur == nil {
		writeJSON(w, http.StatusOK, map[string]any{"top_k": 6, "vram_exp_layers": 1})
		return
	}
	k, v := s.passeur.GetMoETune()
	writeJSON(w, http.StatusOK, map[string]any{"top_k": k, "vram_exp_layers": v})
}

func (s *Server) handleSetLocalTune(w http.ResponseWriter, r *http.Request) {
	var body struct {
		TopK          int32 `json:"top_k"`
		VRAMExpLayers int32 `json:"vram_exp_layers"`
		Reload        bool  `json:"reload"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "JSON invalide"})
		return
	}
	if s.passeur == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "Passeur indisponible"})
		return
	}
	if err := s.passeur.SetMoETune(body.TopK, body.VRAMExpLayers, body.Reload); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if body.Reload && s.flags.EnablePreheat && !s.flags.MVPMode {
		p := s.presets.Active()
		_, _, _ = s.passeur.Preheat(p.PinnedExperts, p.ExpertVRAMBudgetMB)
	}
	log.Printf("[Passeur][MoETune] top_k=%d vram_exp_layers=%d reload=%v", body.TopK, body.VRAMExpLayers, body.Reload)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "top_k": body.TopK, "vram_exp_layers": body.VRAMExpLayers})
}

func (s *Server) handleAutoCalibrate(w http.ResponseWriter, _ *http.Request) {
	curPath := ""
	if s.passeur != nil {
		curPath = s.passeur.ModelPath()
	}
	snap := s.telemetry.Snapshot()
	cal := passeur.ComputeAutoCalibration(curPath, snap.VRAMTotalMB, snap.VRAMUsedMB)
	writeJSON(w, http.StatusOK, cal)
}

func (s *Server) handleApplyAutoCalibrate(w http.ResponseWriter, _ *http.Request) {
	curPath := ""
	if s.passeur != nil {
		curPath = s.passeur.ModelPath()
	}
	snap := s.telemetry.Snapshot()
	cal := passeur.ComputeAutoCalibration(curPath, snap.VRAMTotalMB, snap.VRAMUsedMB)
	thr := int(cal.RecommendedThreads)
	ctx := int(cal.RecommendedCtx)
	p, err := s.presets.UpdateActive(presets.PresetPatch{
		MaxCPUThreads:    &thr,
		MaxContextTokens: &ctx,
	})
	if err == nil && s.passeur != nil {
		s.passeur.SetThreads(cal.RecommendedThreads, 12)
		_ = s.passeur.SetVRAMBudget(cal.RecommendedVRAMMB)
	}
	log.Printf("[AutoCalibrate] Appliqué: %s", cal.Summary)
	writeJSON(w, http.StatusOK, map[string]any{"calibration": cal, "preset": p})
}

var mentionFileRe = regexp.MustCompile(`(?:^|\s)@([A-Za-z0-9_./\\-]+\.[A-Za-z0-9_]+)`)

func resolveAtMentions(workDir, text string) string {
	if workDir == "" {
		return ""
	}
	absWork, err := filepath.Abs(workDir)
	if err != nil {
		return ""
	}
	matches := mentionFileRe.FindAllStringSubmatch(text, 6)
	if len(matches) == 0 {
		return ""
	}
	seen := make(map[string]bool)
	var out strings.Builder
	for _, m := range matches {
		rel := filepath.FromSlash(strings.TrimSpace(m[1]))
		if rel == "" || seen[rel] {
			continue
		}
		seen[rel] = true
		full := filepath.Clean(filepath.Join(absWork, rel))
		if !strings.HasPrefix(strings.ToLower(full), strings.ToLower(absWork)) {
			continue
		}
		info, err := os.Stat(full)
		if err != nil || info.IsDir() || info.Size() > 128*1024 {
			continue
		}
		raw, err := os.ReadFile(full)
		if err != nil {
			continue
		}
		content := string(raw)
		if len(content) > 12000 {
			content = content[:12000] + "\n... (tronqué à 12 Ko)"
		}
		out.WriteString(fmt.Sprintf("\n\n[Fichier @%s]\n```\n%s\n```", filepath.ToSlash(rel), content))
	}
	return out.String()
}

func (s *Server) handleAgentFiles(w http.ResponseWriter, r *http.Request) {
	if s.agentRunner == nil {
		writeJSON(w, http.StatusOK, map[string]any{"files": []string{}})
		return
	}
	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	root := s.agentRunner.WorkDir()
	var files []string
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			if name == ".git" || name == "node_modules" || name == ".anubis_data" || strings.HasPrefix(name, "_backup") {
				return filepath.SkipDir
			}
			return nil
		}
		low := strings.ToLower(name)
		if strings.HasSuffix(low, ".exe") || strings.HasSuffix(low, ".dll") || strings.HasSuffix(low, ".gguf") {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return nil
		}
		relSlash := filepath.ToSlash(rel)
		if q == "" || strings.Contains(strings.ToLower(relSlash), q) {
			files = append(files, relSlash)
		}
		if len(files) >= 30 {
			return filepath.SkipAll
		}
		return nil
	})
	writeJSON(w, http.StatusOK, map[string]any{"files": files})
}

func (s *Server) handleRAGStatus(w http.ResponseWriter, _ *http.Request) {
	chunks, root := 0, ""
	if s.ragIdx != nil {
		chunks, root = s.ragIdx.Stats()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"enabled": s.ragEnabled,
		"chunks":  chunks,
		"root":    root,
	})
}

func (s *Server) handleRAGIndex(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Dir string `json:"dir"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	dir := strings.TrimSpace(body.Dir)
	if dir == "" && s.agentRunner != nil {
		dir = s.agentRunner.WorkDir()
	}
	if dir == "" {
		dir = "."
	}
	files, chunks, err := s.ragIdx.IndexDirectory(dir)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	_ = s.ragIdx.Save(filepath.Join(".anubis_data", "rag_index.json"))
	s.ragEnabled = chunks > 0
	_, root := s.ragIdx.Stats()
	log.Printf("[RAG][Sillage] Indexé %s : %d fichiers, %d chunks", root, files, chunks)
	writeJSON(w, http.StatusOK, map[string]any{
		"enabled": s.ragEnabled,
		"files":   files,
		"chunks":  chunks,
		"root":    root,
	})
}

func (s *Server) handleRAGToggle(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Enabled bool `json:"enabled"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "JSON invalide"})
		return
	}
	s.ragEnabled = body.Enabled
	chunks, root := s.ragIdx.Stats()
	writeJSON(w, http.StatusOK, map[string]any{"enabled": s.ragEnabled, "chunks": chunks, "root": root})
}

func (s *Server) handleVaultList(w http.ResponseWriter, _ *http.Request) {
	if s.vault == nil {
		writeJSON(w, http.StatusOK, map[string]any{"files": []any{}})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"files": s.vault.List()})
}

func (s *Server) handleVaultPin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name string `json:"name"`
		Full bool   `json:"full"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || strings.TrimSpace(body.Name) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "name requis"})
		return
	}
	if err := s.vault.SetPinnedFull(body.Name, body.Full); err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "files": s.vault.List()})
}

func (s *Server) handleVaultDelete(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || strings.TrimSpace(body.Name) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "name requis"})
		return
	}
	s.vault.Delete(body.Name)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "files": s.vault.List()})
}

func (s *Server) handleMemoryList(w http.ResponseWriter, _ *http.Request) {
	if s.memory == nil {
		writeJSON(w, http.StatusOK, map[string]any{"items": []any{}})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": s.memory.List()})
}

func (s *Server) handleMemoryAdd(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Kind string `json:"kind"`
		Text string `json:"text"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "JSON invalide"})
		return
	}
	it, err := s.memory.Add(body.Kind, body.Text)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"item": it, "items": s.memory.List()})
}

func (s *Server) handleMemoryDelete(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.ID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "id requis"})
		return
	}
	s.memory.Delete(body.ID)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "items": s.memory.List()})
}

func (s *Server) handleMemoryFeedback(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Prompt string `json:"prompt"`
		Reply  string `json:"reply"`
		Vote   string `json:"vote"`
		Note   string `json:"note"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || (body.Vote != "up" && body.Vote != "down") {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "vote 'up' ou 'down' requis"})
		return
	}
	it, err := s.memory.RecordFeedback(body.Prompt, body.Reply, body.Vote, body.Note)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	log.Printf("[Memory][Feedback %s] %s", body.Vote, it.Text)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "item": it})
}

func (s *Server) handleMireRoute(w http.ResponseWriter, r *http.Request) {
	type candInput struct {
		Label       string `json:"label"`
		Description string `json:"description"`
	}
	var body struct {
		Query           string      `json:"query"`
		Candidates      []candInput `json:"candidates"`
		MarginThreshold float32     `json:"margin_threshold"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || strings.TrimSpace(body.Query) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "champ 'query' requis"})
		return
	}
	if len(body.Candidates) == 0 {
		body.Candidates = []candInput{
			{Label: "CODE", Description: "Programmation, debug, Go, C, refactoring"},
			{Label: "SYSADMIN", Description: "Linux, Windows, réseau, SSH, pare-feu, système"},
			{Label: "RAG", Description: "Recherche dans les fichiers ou la mémoire locale"},
			{Label: "WEB", Description: "Recherche d'information récente sur Internet"},
		}
	}
	if body.MarginThreshold <= 0 {
		body.MarginThreshold = 0.05
	}

	// Construction du préfixe cloisonné §2.3 avec marqueurs mono-token A..Z et Z pour FALLBACK
	var sb strings.Builder
	sb.WriteString("[MIRE_ROUTER]\nSélectionne exactement une balise par sa lettre, ou Z si ambigu.\n")
	balises := make([]mire.Balise, 0, len(body.Candidates)+1)
	labels := make(map[uint32]string, len(body.Candidates)+1)

	for i, c := range body.Candidates {
		if i >= 25 {
			break
		}
		letter := string(rune('A' + i))
		tokID, err := s.passeur.TokenizeFirst(letter)
		if err != nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": err.Error(), "trigger_autoreg": true})
			return
		}
		id := uint32(i + 1)
		labels[id] = c.Label
		balises = append(balises, mire.Balise{ID: id, Kind: mire.StaticID, TokenID: tokID})
		fmt.Fprintf(&sb, "- %s : %s (%s)\n", letter, c.Label, c.Description)
	}

	fbTok, err := s.passeur.TokenizeFirst("Z")
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": err.Error(), "trigger_autoreg": true})
		return
	}
	const fallbackID uint32 = 999
	labels[fallbackID] = "BALISE_FALLBACK"
	balises = append(balises, mire.Balise{ID: fallbackID, Kind: mire.Fallback, TokenID: fbTok})
	sb.WriteString("- Z : BALISE_FALLBACK (Réponse libre / ambigu)\n")
	fmt.Fprintf(&sb, "\n[REQUETE]\n%s\n\n[SONDE]\nBalise :", strings.TrimSpace(body.Query))

	t0 := time.Now()
	res, err := s.passeur.PointStaticIntent(r.Context(), sb.String(), balises, body.MarginThreshold)
	latMs := float64(time.Since(t0).Microseconds()) / 1000.0
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":              false,
			"error":           err.Error(),
			"trigger_autoreg": true,
			"latency_ms":      latMs,
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":                   true,
		"selected_id":          res.SelectedID,
		"selected_label":       labels[res.SelectedID],
		"top1_prob":            res.Top1Prob,
		"top2_prob":            res.Top2Prob,
		"margin":               res.Margin,
		"trigger_autoreg":      res.TriggerAutoReg,
		"retry_epoch_mismatch": res.RetryEpochMismatch,
		"latency_ms":           latMs,
	})
}

func (s *Server) routePresetWithMire(ctx context.Context, pm *presets.Manager, query string) (string, bool) {
	list := pm.List()
	if len(list) == 0 || strings.TrimSpace(query) == "" {
		return "", false
	}
	var sb strings.Builder
	sb.WriteString("[MIRE_PRESET_ROUTER]\nChoisis une lettre de preset ou Z si ambigu.\n")
	balises := make([]mire.Balise, 0, len(list)+1)
	idToPreset := make(map[uint32]string, len(list))
	for i, p := range list {
		if i >= 25 {
			break
		}
		letter := string(rune('A' + i))
		tokID, err := s.passeur.TokenizeFirst(letter)
		if err != nil {
			return "", false
		}
		id := uint32(i + 1)
		idToPreset[id] = p.ID
		balises = append(balises, mire.Balise{ID: id, Kind: mire.StaticID, TokenID: tokID})
		fmt.Fprintf(&sb, "- %s : %s (%s)\n", letter, p.ID, p.Name)
	}
	fbTok, err := s.passeur.TokenizeFirst("Z")
	if err != nil {
		return "", false
	}
	balises = append(balises, mire.Balise{ID: 999, Kind: mire.Fallback, TokenID: fbTok})
	sb.WriteString("- Z : BALISE_FALLBACK\n\n[REQUETE]\n")
	sb.WriteString(strings.TrimSpace(query))
	sb.WriteString("\n\n[SONDE]\nPreset :")

	res, err := s.passeur.PointStaticIntent(ctx, sb.String(), balises, s.getPipelineTune().MireMarginThreshold)
	if err != nil || res.TriggerAutoReg {
		return "", false
	}
	pid, ok := idToPreset[res.SelectedID]
	return pid, ok
}

func (s *Server) getPipelineTune() PipelineTuneConfig {
	s.pipelineMu.RLock()
	defer s.pipelineMu.RUnlock()
	return s.pipelineTune
}

func (s *Server) loadPipelineTune() {
	b, err := os.ReadFile(filepath.Join(".anubis_data", "pipeline_tune.json"))
	if err != nil {
		return
	}
	var cfg PipelineTuneConfig
	if err := json.Unmarshal(b, &cfg); err != nil {
		return
	}
	if cfg.MireMarginThreshold <= 0 || cfg.MireMarginThreshold > 0.5 {
		cfg.MireMarginThreshold = 0.05
	}
	if cfg.EcumeAutoArchivePct < 50 || cfg.EcumeAutoArchivePct > 98 {
		cfg.EcumeAutoArchivePct = 85
	}
	if cfg.EcumePinnedTurns < 1 {
		cfg.EcumePinnedTurns = 3
	}
	if cfg.SillageRAGTopK < 0 {
		cfg.SillageRAGTopK = 4
	}
	if cfg.SillageRAGMinScore <= 0 {
		cfg.SillageRAGMinScore = 0.15
	}
	if cfg.SillageMemoryTopK < 0 {
		cfg.SillageMemoryTopK = 5
	}
	s.pipelineMu.Lock()
	s.pipelineTune = cfg
	s.pipelineMu.Unlock()
}

func (s *Server) handleGetPipelineTune(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.getPipelineTune())
}

func (s *Server) handleSetPipelineTune(w http.ResponseWriter, r *http.Request) {
	var cfg PipelineTuneConfig
	if err := json.NewDecoder(r.Body).Decode(&cfg); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "JSON invalide: " + err.Error()})
		return
	}
	if cfg.MireMarginThreshold < 0.01 {
		cfg.MireMarginThreshold = 0.01
	} else if cfg.MireMarginThreshold > 0.50 {
		cfg.MireMarginThreshold = 0.50
	}
	if cfg.EcumeAutoArchivePct < 50 {
		cfg.EcumeAutoArchivePct = 50
	} else if cfg.EcumeAutoArchivePct > 98 {
		cfg.EcumeAutoArchivePct = 98
	}
	if cfg.EcumePinnedTurns < 1 {
		cfg.EcumePinnedTurns = 1
	}
	if cfg.SillageRAGTopK < 0 {
		cfg.SillageRAGTopK = 0
	}
	if cfg.SillageRAGMinScore < 0.01 {
		cfg.SillageRAGMinScore = 0.01
	}
	if cfg.SillageMemoryTopK < 0 {
		cfg.SillageMemoryTopK = 0
	}

	s.pipelineMu.Lock()
	s.pipelineTune = cfg
	s.pipelineMu.Unlock()

	_ = os.MkdirAll(".anubis_data", 0o755)
	if b, err := json.MarshalIndent(cfg, "", "  "); err == nil {
		_ = os.WriteFile(filepath.Join(".anubis_data", "pipeline_tune.json"), b, 0o644)
	}
	log.Printf("[PipelineTune] mire=%v (marge=%.2f, preheat=%v) | ecume=%v (archive=%d%%, pinned=%d) | sillage (ragK=%d, min=%.2f, memK=%d)",
		cfg.MireEnabled, cfg.MireMarginThreshold, cfg.MirePreheatMoE,
		cfg.EcumeEnabled, cfg.EcumeAutoArchivePct, cfg.EcumePinnedTurns,
		cfg.SillageRAGTopK, cfg.SillageRAGMinScore, cfg.SillageMemoryTopK)
	writeJSON(w, http.StatusOK, cfg)
}

// ListenAndServe démarre le serveur HTTP et gère l'arrêt propre sur annulation du contexte.
func (s *Server) ListenAndServe(ctx context.Context, addr string) error {
	s.listenAddr = addr
	telemetry.StartTrameUDPListener(ctx, ".anubis_data")
	httpSrv := &http.Server{
		Addr:              addr,
		Handler:           s.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case <-ctx.Done():
		if s.widget != nil {
			s.widget.Close()
		}
		shutCtx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
		defer cancel()
		if err := httpSrv.Shutdown(shutCtx); err != nil {
			_ = httpSrv.Close()
		}
		return nil
	case err := <-errCh:
		return err
	}
}
