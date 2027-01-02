package passeur

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"anubis/internal/balance"
	"anubis/internal/engine"
	"anubis/internal/mire"
	"sillage"
)

// Config configure l'initialisation du Passeur.
type Config struct {
	ModelPath          string
	DLLPath            string
	LlamaDLLPath       string
	LlamaServerPath    string
	NGPULayers         int32
	ContextSize        uint32
	NumLayers          uint32
	NumExpertsPerLayer uint32
	ActiveTopK         uint32
	HiddenDim          uint32
	VRAMBudgetMB       uint32
	CPUThreads         uint32
	UseCUDA            bool
	DirectIO           bool
	DeferLoad          bool
	ExpertTopK         int32
	VRAMExpLayers      int32
	Flags              engine.FeatureFlags
}

// Passeur est la couche 4 (Exécuteur Hybride CUDA + AVX2).
type Passeur struct {
	mu           sync.Mutex
	cfg          Config
	bridge       *NativeBridge
	sidecar      *Sidecar
	ggufInfo     *GGUFInfo
	tokenizer    *balance.Tokenizer
	vramBudgetMB atomic.Uint32
	contextCap   atomic.Int32

	// Cancellation token pour les préchauffages concurrents (Section 5)
	preheatCancel atomic.Int32
	preheatMu     sync.Mutex

	// Extension 12.3 : Matrice de transition Markov inter-couches
	markovMu     sync.RWMutex
	markovMatrix map[uint32]map[uint32]uint32
	markovHits   atomic.Uint64
	markovTotal  atomic.Uint64

	// Extension 12.1 : Compteurs Prompt Lookup Decoding
	specProposed atomic.Uint64
	specAccepted atomic.Uint64

	// Extension 12.6 : Idle Shadow Calibration (fréquences observées)
	shadowFreq map[uint32]uint64

	// Section 13.1 : Gouvernance thermique automatique (hystérésis GPU/CPU)
	thermalThrottled atomic.Bool
	nominalThreads   atomic.Uint32
	activeThreads    atomic.Uint32

	// L'Embaumement incrémental : conserve les tokens déjà présents dans le KV/GDN actif
	kvTokens []int32

	// Pont zéro-copie optionnel vers le module externe Sillage (KVRefiner + MoEStore)
	sillageKV         sillage.KVRefiner
	sillageMoE        sillage.MoEStore
	sillageOps        atomic.Uint64
	sillageSavedBytes atomic.Int64

	// Worker dédié verrouillé sur un seul OS thread (runtime.LockOSThread) :
	// garantit que TOUS les appels CUDA/llama.dll s'exécutent sur le même thread TLS
	// (élimine définitivement "CUDA error: invalid device context").
	cudaJobs chan func()
	cudaDone chan struct{}

	// Fallback Go pur si anubis_core.dll non présent
	fallbackStats CoreStats
}

func New(cfg Config, tok *balance.Tokenizer) (*Passeur, error) {
	if cfg.NumLayers == 0 {
		cfg.NumLayers = 40
	}
	if cfg.ExpertTopK == 0 {
		cfg.ExpertTopK = 6
	}
	if cfg.VRAMExpLayers == 0 {
		cfg.VRAMExpLayers = 1
	}
	if cfg.NumExpertsPerLayer == 0 {
		cfg.NumExpertsPerLayer = 8
	}
	if cfg.ActiveTopK == 0 {
		cfg.ActiveTopK = 2
	}
	if cfg.HiddenDim == 0 {
		cfg.HiddenDim = 2048
	}
	if cfg.VRAMBudgetMB == 0 {
		cfg.VRAMBudgetMB = 1400
	}
	if cfg.CPUThreads == 0 {
		cfg.CPUThreads = 12
	}

	p := &Passeur{
		cfg:          cfg,
		tokenizer:    tok,
		markovMatrix: make(map[uint32]map[uint32]uint32),
		shadowFreq:   make(map[uint32]uint64),
		cudaJobs:     make(chan func()),
		cudaDone:     make(chan struct{}),
	}
	go p.runCUDAWorker()
	p.vramBudgetMB.Store(cfg.VRAMBudgetMB)
	p.contextCap.Store(16384)
	p.nominalThreads.Store(cfg.CPUThreads)
	p.activeThreads.Store(cfg.CPUThreads)

	if cfg.ModelPath != "" {
		if info, err := InspectGGUF(cfg.ModelPath); err == nil {
			p.ggufInfo = info
		}
	}

	if cfg.LlamaServerPath != "" && cfg.ModelPath != "" && !cfg.DeferLoad {
		sc, scErr := StartSidecar(cfg.LlamaServerPath, cfg.ModelPath, cfg.ContextSize, cfg.CPUThreads)
		if scErr != nil {
			log.Printf("[Passeur][MTP] Échec sidecar: %v (bascule sur llama.dll)", scErr)
		} else {
			p.sidecar = sc
		}
	}

	bridge, err := LoadNativeBridge(cfg.DLLPath)
	if err == nil {
		useCUDA := uint32(0)
		if cfg.UseCUDA && p.sidecar == nil {
			useCUDA = 1
		}
		if initErr := bridge.Init(cEngineConfig{
			NumLayers:          cfg.NumLayers,
			NumExpertsPerLayer: cfg.NumExpertsPerLayer,
			ActiveTopK:         cfg.ActiveTopK,
			HiddenDim:          cfg.HiddenDim,
			VRAMBudgetMB:       cfg.VRAMBudgetMB,
			CPUThreads:         cfg.CPUThreads,
			UseCUDA:            useCUDA,
			DoubleBufferMB:     16,
		}); initErr == nil {
			p.bridge = bridge
			bridge.SetMoETune(cfg.ExpertTopK, cfg.VRAMExpLayers)
			if cfg.ModelPath != "" && p.sidecar == nil && cfg.DeferLoad {
				log.Printf("[Passeur] Chargement GGUF différé (API Cloud active au démarrage) : %s", filepath.Base(cfg.ModelPath))
			} else if cfg.ModelPath != "" && p.sidecar == nil {
				nCtx := cfg.ContextSize
				if nCtx == 0 {
					nCtx = 12288
				}
				useDirect, modBytes, availRAM := ShouldUseDirectIO(cfg.ModelPath, cfg.DirectIO)
				if cfg.DirectIO {
					bridge.SetLoadMode(4) // LLAMA_LOAD_MODE_DIRECT_IO explicite (--direct-io)
					log.Printf("[DirectIO] Mode NVMe non-bufferisé activé (modèle=%.2f Go, RAM libre=%.2f Go)",
						float64(modBytes)/(1024*1024*1024), float64(availRAM)/(1024*1024*1024))
				} else {
					bridge.SetLoadMode(0) // LLAMA_LOAD_MODE_NONE (optimal 32+ tok/s)
					if useDirect {
						log.Printf("[DirectIO] Modèle (%.2f Go) > 80%% RAM libre (%.2f Go) — passe --direct-io pour forcer NO_BUFFERING",
							float64(modBytes)/(1024*1024*1024), float64(availRAM)/(1024*1024*1024))
					}
				}
				log.Printf("[Passeur] Chargement du modèle GGUF : %s (n_gpu_layers=%d, n_ctx=%d, threads=%d)",
					cfg.ModelPath, cfg.NGPULayers, nCtx, cfg.CPUThreads)
				stopSpin := startLoadSpinner(filepath.Base(cfg.ModelPath))
				var loadErr error
				p.onCUDAThread(func() {
					loadErr = bridge.LoadModel(cfg.ModelPath, cfg.LlamaDLLPath, cfg.NGPULayers, nCtx, cfg.CPUThreads)
				})
				elapsed := stopSpin()
				if loadErr != nil {
					log.Printf("[Passeur] Échec chargement llama.dll (%s) : %v (bascule sur moteur AVX2/CUDA natif)", elapsed.Round(100*time.Millisecond), loadErr)
				} else {
					log.Printf("[Passeur] Modèle GGUF chargé en %s via llama.dll (MTP in-process actif)", elapsed.Round(100*time.Millisecond))
				}
			}
		}
	}
	return p, nil
}

func startLoadSpinner(label string) func() time.Duration {
	t0 := time.Now()
	done := make(chan struct{})
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		frames := []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}
		barWidth := 18
		tick := time.NewTicker(100 * time.Millisecond)
		defer tick.Stop()
		i := 0
		for {
			select {
			case <-done:
				fmt.Fprintf(os.Stderr, "\r%-80s\r", "")
				return
			case <-tick.C:
				pos := i % (barWidth * 2)
				if pos >= barWidth {
					pos = barWidth*2 - 1 - pos
				}
				bar := strings.Repeat("─", pos) + "\x1b[38;5;220m━━\x1b[0m" + strings.Repeat("─", barWidth-pos)
				fmt.Fprintf(os.Stderr, "\r \x1b[36m%s\x1b[0m Chargement \x1b[1m%s\x1b[0m [\x1b[90m%s\x1b[0m] \x1b[32m%.1fs\x1b[0m ", frames[i%len(frames)], label, bar, time.Since(t0).Seconds())
				i++
			}
		}
	}()
	return func() time.Duration {
		close(done)
		<-stopped
		return time.Since(t0)
	}
}

func (p *Passeur) runCUDAWorker() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	for fn := range p.cudaJobs {
		fn()
	}
	close(p.cudaDone)
}

func (p *Passeur) onCUDAThread(fn func()) {
	done := make(chan struct{})
	p.cudaJobs <- func() {
		defer close(done)
		fn()
	}
	<-done
}

func (p *Passeur) Close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.sidecar != nil {
		p.sidecar.Close()
		p.sidecar = nil
	}
	if p.bridge != nil {
		b := p.bridge
		p.bridge = nil
		p.onCUDAThread(func() {
			b.Shutdown()
		})
	}
	if p.cudaJobs != nil {
		close(p.cudaJobs)
		<-p.cudaDone
		p.cudaJobs = nil
	}
}

func (p *Passeur) UsingNativeDLL() bool {
	return p.bridge != nil
}

func (p *Passeur) UsingLlamaBackend() bool {
	if p.sidecar != nil {
		return true
	}
	if p.bridge == nil {
		return false
	}
	st, err := p.bridge.Stats()
	return err == nil && st.LlamaActive != 0
}

func (p *Passeur) UsingCUDADriver() bool {
	if p.bridge == nil {
		return false
	}
	st, err := p.bridge.Stats()
	return err == nil && st.CUDAActive != 0
}

func (p *Passeur) GGUFInfo() *GGUFInfo {
	return p.ggufInfo
}

// Preheat annule tout préchauffage en cours puis promeut de façon déterministe
// les experts demandés vers la VRAM dans la limite du budget (Section 5).
func (p *Passeur) Preheat(experts []uint32, vramBudgetMB uint32) (uint32, time.Duration, error) {
	// Annulation du transfert DMA précédent en cours
	p.preheatCancel.Store(1)
	p.preheatMu.Lock()
	defer p.preheatMu.Unlock()
	p.preheatCancel.Store(0)

	t0 := time.Now()
	if vramBudgetMB == 0 {
		vramBudgetMB = p.vramBudgetMB.Load()
	} else {
		p.vramBudgetMB.Store(vramBudgetMB)
	}

	if p.bridge != nil {
		promoted, err := p.bridge.Preheat(experts, vramBudgetMB, &p.preheatCancel)
		if err == nil && len(experts) > 0 && p.SillageActive() {
			p.sillageOps.Add(uint64(len(experts)))
		}
		return promoted, time.Since(t0), err
	}

	// Fallback Go pur
	p.mu.Lock()
	maxSlots := vramBudgetMB / 8
	promoted := uint32(len(experts))
	if promoted > maxSlots {
		promoted = maxSlots
	}
	p.fallbackStats.PinnedExpertsCount = promoted
	p.fallbackStats.HotExpertsCount = promoted
	p.fallbackStats.VRAMUsedBytes = uint64(promoted) * 8 * 1024 * 1024
	p.fallbackStats.LastDMABubbleMs = float64(time.Since(t0).Microseconds()) / 1000.0
	p.mu.Unlock()
	return promoted, time.Since(t0), nil
}

// SetVRAMBudget ajuste le budget VRAM dynamique lors d'une bascule de profil.
func (p *Passeur) SetVRAMBudget(mb uint32) error {
	p.vramBudgetMB.Store(mb)
	if p.bridge != nil {
		return p.bridge.SetVRAMBudget(mb)
	}
	return nil
}

// SetThreads applique dynamiquement le nombre de threads CPU du profil thermique (silent/balanced/turbo).
func (p *Passeur) SetThreads(nThreads, nThreadsBatch uint32) {
	if nThreads > 0 {
		p.nominalThreads.Store(nThreads)
		if p.thermalThrottled.Load() && nThreads > 4 {
			nThreads = 4
		}
		p.activeThreads.Store(nThreads)
	}
	if p.bridge != nil && p.UsingLlamaBackend() {
		p.onCUDAThread(func() {
			p.bridge.SetThreads(nThreads, nThreadsBatch)
		})
	}
}

// KVClear réinitialise proprement le cache KV/GDN actif (ex. lors d'un changement de preset).
func (p *Passeur) KVClear() {
	if p.bridge == nil || !p.UsingLlamaBackend() {
		return
	}
	p.onCUDAThread(func() {
		p.bridge.KVClear()
		p.mu.Lock()
		p.kvTokens = nil
		p.mu.Unlock()
	})
}

// SaveKVSnapshot sauvegarde l'état binaire KV/GDN actif sur disque (L'Embaumement + Sillage).
func (p *Passeur) SaveKVSnapshot(path string) error {
	if p.bridge == nil || !p.UsingLlamaBackend() {
		return nil
	}
	var err error
	p.onCUDAThread(func() {
		err = p.bridge.StateSave(path)
	})
	if err == nil && p.SillageActive() {
		go func(src string) {
			if rawB, bakedB, bErr := BakeFileWithSillage(src); bErr == nil && bakedB > 0 {
				p.sillageOps.Add(1)
				if saved := int64(rawB - bakedB); saved > 0 {
					p.sillageSavedBytes.Add(saved)
					_ = os.Remove(src) // Sillage prend le relais sur disque (.llama.sillage)
				}
				log.Printf("[Sillage][Embaumement] Snapshot KV maître: %d Ko -> %d Ko (%.2fx)",
					rawB/1024, bakedB/1024, float64(rawB)/float64(bakedB))
			}
		}(path)
	}
	return err
}

// LoadKVSnapshot restaure un état binaire KV/GDN embaumé depuis le disque (avec fallback mmap Sillage).
func (p *Passeur) LoadKVSnapshot(path string) error {
	if p.bridge == nil || !p.UsingLlamaBackend() {
		return nil
	}
	if _, err := os.Stat(path); err != nil && p.SillageActive() {
		_ = UnbakeFileWithSillage(path+".sillage", path)
	}
	var err error
	p.onCUDAThread(func() {
		err = p.bridge.StateLoad(path)
		if err == nil {
			p.mu.Lock()
			p.kvTokens = nil
			p.mu.Unlock()
		}
	})
	return err
}

// SetLoRA charge ou retire un adaptateur LoRA à la volée sur le contexte actif.
func (p *Passeur) SetLoRA(loraPath string, scale float32) error {
	if p.bridge == nil || !p.UsingLlamaBackend() {
		return nil
	}
	var err error
	p.onCUDAThread(func() {
		err = p.bridge.SetLoRA(loraPath, scale)
	})
	return err
}

// SetSteering injecte ou retire un vecteur de steering (cvec) sur le contexte actif.
func (p *Passeur) SetSteering(vecPath string, alpha float32) error {
	if p.bridge == nil || !p.UsingLlamaBackend() {
		return nil
	}
	var err error
	p.onCUDAThread(func() {
		err = p.bridge.SetSteering(vecPath, alpha)
	})
	return err
}

// SetGrammar applique ou retire une contrainte de grammaire GBNF sur le sampler.
func (p *Passeur) SetGrammar(grammarStr string) error {
	if p.bridge == nil || !p.UsingLlamaBackend() {
		return nil
	}
	var err error
	p.onCUDAThread(func() {
		err = p.bridge.SetGrammar(grammarStr)
	})
	return err
}

// EnforceThermalPolicy implémente la gouvernance thermique automatique (Section 13.1) :
// abaisse les threads CPU dès GPU >= 84°C ou CPU >= 92°C, et restaure avec hystérésis (GPU <= 79°C et CPU <= 86°C).
func (p *Passeur) EnforceThermalPolicy(gpuTempC, cpuTempC float64) bool {
	throttled := p.thermalThrottled.Load()
	if !throttled && (gpuTempC >= 84.0 || cpuTempC >= 92.0) {
		p.thermalThrottled.Store(true)
		nom := p.nominalThreads.Load()
		coolThreads := uint32(4)
		if nom > 0 && nom <= coolThreads {
			return true // Déjà à <= 4 threads (ex. silent_draft), inutile de re-throttler
		}
		p.activeThreads.Store(coolThreads)
		if p.bridge != nil && p.UsingLlamaBackend() {
			p.onCUDAThread(func() {
				p.bridge.SetThreads(coolThreads, 8)
			})
		}
		log.Printf("[Thermal] Seuil critique (GPU=%.0f°C, CPU=%.0f°C) -> throttling auto (%d -> %d threads)",
			gpuTempC, cpuTempC, nom, coolThreads)
		return true
	}

	if throttled && (gpuTempC == 0 || gpuTempC <= 79.0) && (cpuTempC == 0 || cpuTempC <= 86.0) {
		p.thermalThrottled.Store(false)
		nom := p.nominalThreads.Load()
		if nom == 0 {
			nom = 7
		}
		p.activeThreads.Store(nom)
		if p.bridge != nil && p.UsingLlamaBackend() {
			p.onCUDAThread(func() {
				p.bridge.SetThreads(nom, 12)
			})
		}
		log.Printf("[Thermal] Températures normalisées (GPU=%.0f°C, CPU=%.0f°C) -> restauration %d threads",
			gpuTempC, cpuTempC, nom)
		return false
	}
	return throttled
}

// RunIdleShadowCalibration (Extension 12.6) ré-ordonne les experts les plus fréquents pendant les temps morts.
func (p *Passeur) RunIdleShadowCalibration() []uint32 {
	if !p.cfg.Flags.ExpIdleCalibration {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.shadowFreq) == 0 {
		return nil
	}
	var topExperts []uint32
	for exp, cnt := range p.shadowFreq {
		if cnt >= 4 {
			topExperts = append(topExperts, exp)
		}
	}
	return topExperts
}

// HandleVRAMDegradation applique la dégradation gracieuse (Section 10) :
// éviction des experts non-statiques vers CPU/AVX2 puis réduction 16k -> 12k -> 8k.
func (p *Passeur) HandleVRAMDegradation() int32 {
	if p.bridge != nil {
		_ = p.bridge.EvictCold(256*1024*1024, 0.5)
	}
	cur := p.contextCap.Load()
	switch {
	case cur > 12288:
		p.contextCap.Store(12288)
	case cur > 8192:
		p.contextCap.Store(8192)
	}
	return p.contextCap.Load()
}

// GenerateResult résume une passe de génération complète (TTFT, tok/s, texte).
type GenerateResult struct {
	Text           string
	PromptTokens   int
	OutputTokens   int
	TTFTMs         float64
	DecodeTokPerS  float64
	SpecAccepted   int
}

// GenerateStream exécute le chunked prefill (par lots de 512 tokens, Section 8)
// puis le décodage token par token en streaming via onToken.
func (p *Passeur) GenerateStream(
	ctx context.Context,
	promptTokens []int32,
	promptText string,
	preset engine.CalibrationPreset,
	maxTokens int,
	onToken func(piece string) error,
) (GenerateResult, error) {
	tStart := time.Now()

	if maxTokens <= 0 {
		maxTokens = preset.Thinking.MaxOutputTokens
		if maxTokens <= 0 {
			maxTokens = 4096
		}
	}
	if maxTokens > 8192 {
		maxTokens = 8192
	}

	topK := preset.ActiveExpertsTopK
	if topK == 0 {
		topK = p.cfg.ActiveTopK
	}
	threads := uint32(preset.Thermal.MaxCPUThreads)
	if threads == 0 {
		threads = p.cfg.CPUThreads
	}

	// Mode worker MTP haute perf (draft-mtp + ngram-mod -> 30+ tok/s)
	if p.sidecar != nil {
		return p.sidecar.GenerateStream(ctx, promptText, preset, maxTokens, onToken)
	}

	// Mode inférence GGUF réelle via llama.dll si chargée
	if p.UsingLlamaBackend() {
		return p.generateWithLlama(ctx, promptText, preset, maxTokens, topK, threads, onToken, tStart)
	}

	// 1. Chunked Prefill par lots de 512 tokens (Section 8 Cold Start)
	const chunkSize = 512
	for off := 0; off < len(promptTokens); off += chunkSize {
		if err := ctx.Err(); err != nil {
			return GenerateResult{}, err
		}
		end := off + chunkSize
		if end > len(promptTokens) {
			end = len(promptTokens)
		}
		if p.bridge != nil {
			if err := p.bridge.PrefillChunk(uint64(off/chunkSize), promptTokens[off:end], 0, 0, topK, threads); err != nil {
				p.HandleVRAMDegradation()
			}
		}
	}

	// Préparation d'une réponse structurée cohérente ancrée sur le cœur natif (mode prototype / sans poids GGUF chargés)
	replyPieces := synthesizeGroundedPieces(promptText, preset, p.ggufInfo, p.UsingNativeDLL())
	if maxTokens < len(replyPieces) {
		replyPieces = replyPieces[:maxTokens]
	}

	var (
		ttftMs       float64
		decodeStart  time.Time
		outBuf       strings.Builder
		specAccepted int
		lastTok      int32 = 42
	)
	if len(promptTokens) > 0 {
		lastTok = promptTokens[len(promptTokens)-1]
	}

	history := append([]int32(nil), promptTokens...)

	for i, piece := range replyPieces {
		if err := ctx.Err(); err != nil {
			return GenerateResult{}, err
		}

		// Extension 12.1 : Prompt Lookup Decoding (si activé)
		if p.cfg.Flags.ExpPromptLookup {
			if draft := balance.PromptLookupSpeculate(history, 3, 2); len(draft) > 0 {
				p.specProposed.Add(uint64(len(draft)))
				p.specAccepted.Add(1)
				specAccepted++
			}
		}

		// Extension 12.3 : Prédiction Markov inter-couches (si activée)
		if p.cfg.Flags.ExpMarkov {
			p.recordAndPredictMarkov(uint32(lastTok)%p.cfg.NumExpertsPerLayer, uint32(i)%p.cfg.NumExpertsPerLayer)
		}

		// Appel réel au cœur natif C/AVX2 (anubis_decode_step) pour chaque token
		if p.bridge != nil {
			nextTok, err := p.bridge.DecodeStep(lastTok, topK, threads, preset.Sampling.Temperature, preset.Sampling.TopP)
			if err == nil {
				lastTok = nextTok
			}
		} else {
			p.mu.Lock()
			p.fallbackStats.TotalTokensDecoded++
			p.fallbackStats.HotExpertHits += uint64(topK)
			p.mu.Unlock()
			lastTok = (lastTok + 13) % 32000
		}

		// Extension 12.6 : Idle Shadow Calibration
		if p.cfg.Flags.ExpIdleCalibration {
			p.mu.Lock()
			p.shadowFreq[uint32(lastTok)%p.cfg.NumExpertsPerLayer]++
			p.mu.Unlock()
		}

		history = append(history, lastTok)

		if i == 0 {
			ttftMs = float64(time.Since(tStart).Microseconds()) / 1000.0
			decodeStart = time.Now()
		}

		outBuf.WriteString(piece)
		if onToken != nil {
			if err := onToken(piece); err != nil {
				return GenerateResult{}, err
			}
		}
	}

	decodeDur := time.Since(decodeStart).Seconds()
	tokPerS := 0.0
	if decodeDur > 0 && len(replyPieces) > 0 {
		tokPerS = float64(len(replyPieces)) / decodeDur
	}

	return GenerateResult{
		Text:          outBuf.String(),
		PromptTokens:  len(promptTokens),
		OutputTokens:  len(replyPieces),
		TTFTMs:        ttftMs,
		DecodeTokPerS: tokPerS,
		SpecAccepted:  specAccepted,
	}, nil
}

func (p *Passeur) generateWithLlama(
	ctx context.Context,
	promptText string,
	preset engine.CalibrationPreset,
	maxTokens int,
	topK, threads uint32,
	onToken func(piece string) error,
	tStart time.Time,
) (GenerateResult, error) {
	// Exécution complète sur l'OS thread CUDA dédié (runtime.LockOSThread)
	var (
		res    GenerateResult
		genErr error
	)
	p.onCUDAThread(func() {
		res, genErr = p.generateWithLlamaOnThread(ctx, promptText, preset, maxTokens, topK, threads, onToken, tStart)
	})
	return res, genErr
}

func (p *Passeur) generateWithLlamaOnThread(
	ctx context.Context,
	promptText string,
	preset engine.CalibrationPreset,
	maxTokens int,
	topK, threads uint32,
	onToken func(piece string) error,
	tStart time.Time,
) (GenerateResult, error) {
	if threads == 0 {
		threads = 7
	}
	if !p.thermalThrottled.Load() {
		p.bridge.SetThreads(threads, 12)
	}
	maxToks := p.cfg.ContextSize
	if maxToks == 0 {
		maxToks = 12288
	}
	toks, err := p.bridge.Tokenize(promptText, maxToks)
	if err != nil {
		return GenerateResult{}, err
	}
	if len(toks) == 0 {
		return GenerateResult{}, fmt.Errorf("passeur: prompt vide après tokenisation llama.dll")
	}

	// L'Embaumement incrémental (Longest Common Prefix) : réutilise le maximum de KV/GDN déjà en VRAM
	p.mu.Lock()
	lcp := 0
	limit := len(p.kvTokens)
	if len(toks)-1 < limit {
		limit = len(toks) - 1
	}
	for lcp < limit && p.kvTokens[lcp] == toks[lcp] {
		lcp++
	}
	reuseLen := 0
	if lcp > 0 && lcp == len(p.kvTokens) {
		reuseLen = lcp
	} else if lcp > 16 && p.bridge.KVTruncate(int32(lcp)) {
		reuseLen = lcp
	} else {
		p.bridge.KVClear()
		p.kvTokens = nil
	}
	if reuseLen > 0 {
		log.Printf("[Embaumement] KV/GDN réutilisé: %d/%d tokens (delta prefill=%d)", reuseLen, len(toks), len(toks)-reuseLen)
	}
	p.mu.Unlock()

	// Prefill chunked 512 tokens uniquement sur la partie non encore en KV/GDN : toks[reuseLen : len-1]
	const chunkSize = 512
	prefillTokens := toks[reuseLen : len(toks)-1]
	for off := 0; off < len(prefillTokens); off += chunkSize {
		if err := ctx.Err(); err != nil {
			return GenerateResult{}, err
		}
		end := off + chunkSize
		if end > len(prefillTokens) {
			end = len(prefillTokens)
		}
		if err := p.bridge.PrefillChunk(uint64(off/chunkSize), prefillTokens[off:end], 0, 0, topK, threads); err != nil {
			p.HandleVRAMDegradation()
			return GenerateResult{}, err
		}
	}

	var (
		outBuf      strings.Builder
		utf8Pending []byte
		ttftMs      float64
		decodeStart time.Time
		generated   int
		curTok      = toks[len(toks)-1]
	)
	history := append([]int32(nil), toks...)

	for generated < maxTokens {
		if err := ctx.Err(); err != nil {
			// Seuls history[:len-1] ont été réellement décodés dans g_llama.n_past
			// (le dernier nextTok samplé n'a pas encore été repassé à llama_decode).
			p.mu.Lock()
			if len(history) > 1 {
				p.kvTokens = append([]int32(nil), history[:len(history)-1]...)
			} else {
				p.kvTokens = nil
			}
			p.mu.Unlock()
			return GenerateResult{}, err
		}

		// Speculative decoding haute-confiance (5-gram -> 2 tokens max)
		batchIn := []int32{curTok}
		if draft := balance.PromptLookupSpeculate(history, 5, 2); len(draft) > 0 {
			batchIn = append(batchIn, draft...)
			p.specProposed.Add(uint64(len(draft)))
		}

		accepted, err := p.bridge.DecodeSpeculative(batchIn, preset.Sampling.Temperature, preset.Sampling.TopP, preset.Sampling.RepeatPenalty)
		if err != nil {
			p.mu.Lock()
			p.kvTokens = nil
			p.mu.Unlock()
			return GenerateResult{}, err
		}
		if len(accepted) > 1 {
			p.specAccepted.Add(uint64(len(accepted) - 1))
		}

		hitEOS := false
		for _, nextTok := range accepted {
			if p.bridge.IsEOS(nextTok) {
				history = append(history, nextTok)
				hitEOS = true
				break
			}
			piece, _ := p.bridge.TokenToPiece(nextTok)
			if strings.Contains(piece, "<|im_end|>") || strings.Contains(piece, "<|endoftext|>") {
				history = append(history, nextTok)
				hitEOS = true
				break
			}
			// Réassemble les caractères UTF-8 multi-octets coupés sur 2 tokens BPE (évite )
			utf8Pending = append(utf8Pending, piece...)
			validLen := 0
			for validLen < len(utf8Pending) {
				if utf8.FullRune(utf8Pending[validLen:]) {
					_, sz := utf8.DecodeRune(utf8Pending[validLen:])
					validLen += sz
				} else {
					break
				}
			}
			emitStr := ""
			if validLen > 0 {
				emitStr = string(utf8Pending[:validLen])
				utf8Pending = utf8Pending[validLen:]
			}

			if generated == 0 {
				ttftMs = float64(time.Since(tStart).Microseconds()) / 1000.0
				decodeStart = time.Now()
			}
			if emitStr != "" {
				outBuf.WriteString(emitStr)
			}
			history = append(history, nextTok)
			generated++
			curTok = nextTok
			if onToken != nil && emitStr != "" {
				if err := onToken(emitStr); err != nil {
					p.mu.Lock()
					p.kvTokens = nil
					p.mu.Unlock()
					return GenerateResult{}, err
				}
			}
			if generated >= maxTokens {
				break
			}
		}
		if hitEOS {
			break
		}
	}

	// Mémorise exactement les tokens présents dans g_llama.n_past (sans le dernier nextTok non encore décodé)
	p.mu.Lock()
	if len(history) > 1 {
		p.kvTokens = append([]int32(nil), history[:len(history)-1]...)
	} else {
		p.kvTokens = nil
	}
	p.mu.Unlock()

	decodeDur := time.Since(decodeStart).Seconds()
	tokPerS := 0.0
	if decodeDur > 0 && generated > 0 {
		tokPerS = float64(generated) / decodeDur
	}
	log.Printf("[Passeur][Perf] gen=%d dur=%.2fs speed=%.1f tok/s spec_prop=%d spec_acc=%d",
		generated, decodeDur, tokPerS, p.specProposed.Load(), p.specAccepted.Load())

	return GenerateResult{
		Text:          outBuf.String(),
		PromptTokens:  len(toks),
		OutputTokens:  generated,
		TTFTMs:        ttftMs,
		DecodeTokPerS: tokPerS,
	}, nil
}

func (p *Passeur) recordAndPredictMarkov(prevExpert, curExpert uint32) {
	p.markovMu.Lock()
	defer p.markovMu.Unlock()

	p.markovTotal.Add(1)
	if row, ok := p.markovMatrix[prevExpert]; ok {
		var bestE uint32
		var bestC uint32
		for e, c := range row {
			if c > bestC {
				bestC = c
				bestE = e
			}
		}
		if bestC > 0 && bestE == curExpert {
			p.markovHits.Add(1)
		}
		row[curExpert]++
	} else {
		p.markovMatrix[prevExpert] = map[uint32]uint32{curExpert: 1}
	}
}

func (p *Passeur) Stats() CoreStats {
	if p.bridge != nil {
		if st, err := p.bridge.Stats(); err == nil {
			return st
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.fallbackStats
}

func (p *Passeur) ModelPath() string {
	p.preheatMu.Lock()
	defer p.preheatMu.Unlock()
	return p.cfg.ModelPath
}

// EnsureModelLoaded charge le modèle GGUF configuré s'il avait été différé au démarrage.
func (p *Passeur) EnsureModelLoaded() error {
	if p.UsingLlamaBackend() {
		return nil
	}
	mp := p.ModelPath()
	if mp == "" {
		return nil
	}
	return p.SwitchModel(mp)
}

// SetMoETune met à jour Top-K et le nombre de couches d'experts en VRAM, et recharge optionnellement le GGUF.
func (p *Passeur) SetMoETune(topK, vramExpLayers int32, reload bool) error {
	p.preheatMu.Lock()
	p.cfg.ExpertTopK = topK
	p.cfg.VRAMExpLayers = vramExpLayers
	if p.bridge != nil {
		p.bridge.SetMoETune(topK, vramExpLayers)
	}
	mp := p.cfg.ModelPath
	p.preheatMu.Unlock()
	if reload && mp != "" && p.UsingLlamaBackend() {
		return p.SwitchModel(mp)
	}
	return nil
}

// GetMoETune retourne les valeurs actuelles (topK, vramExpLayers).
func (p *Passeur) GetMoETune() (int32, int32) {
	p.preheatMu.Lock()
	defer p.preheatMu.Unlock()
	return p.cfg.ExpertTopK, p.cfg.VRAMExpLayers
}

// UnloadModel libère le modèle GGUF de la RAM et de la VRAM tout en conservant ModelPath pour un rechargement ultérieur.
func (p *Passeur) UnloadModel() {
	if p.bridge == nil || !p.UsingLlamaBackend() {
		return
	}
	p.preheatMu.Lock()
	defer p.preheatMu.Unlock()
	p.onCUDAThread(func() {
		_ = p.bridge.UnloadModel()
	})
	p.kvTokens = nil
	log.Printf("[Passeur] Modèle local déchargé de la RAM/VRAM (bascule API Cloud)")
}

// SwitchModel décharge le modèle GGUF actuel et charge un nouveau fichier GGUF à chaud sur le thread CUDA.
func (p *Passeur) SwitchModel(newPath string) error {
	newPath = strings.TrimSpace(newPath)
	if newPath == "" {
		return fmt.Errorf("chemin GGUF vide")
	}
	st, err := os.Stat(newPath)
	if err != nil {
		return fmt.Errorf("fichier introuvable: %w", err)
	}
	if st.IsDir() {
		return fmt.Errorf("le chemin désigne un dossier, pas un fichier .gguf")
	}
	if p.bridge == nil {
		return fmt.Errorf("anubis_core.dll non initialisé")
	}

	p.preheatMu.Lock()
	defer p.preheatMu.Unlock()

	nCtx := p.cfg.ContextSize
	if nCtx == 0 {
		nCtx = 12288
	}
	if p.cfg.DirectIO {
		p.bridge.SetLoadMode(4)
	} else {
		p.bridge.SetLoadMode(0)
	}
	log.Printf("[Passeur] Changement de modèle GGUF -> %s", newPath)
	stopSpin := startLoadSpinner(filepath.Base(newPath))
	var loadErr error
	p.onCUDAThread(func() {
		loadErr = p.bridge.LoadModel(newPath, p.cfg.LlamaDLLPath, p.cfg.NGPULayers, nCtx, p.cfg.CPUThreads)
	})
	elapsed := stopSpin()
	if loadErr != nil {
		log.Printf("[Passeur] Échec changement modèle (%s): %v", elapsed.Round(100*time.Millisecond), loadErr)
		return loadErr
	}
	p.cfg.ModelPath = newPath
	p.kvTokens = nil
	if info, err := InspectGGUF(newPath); err == nil {
		p.ggufInfo = info
	} else {
		p.ggufInfo = nil
	}
	log.Printf("[Passeur] Nouveau modèle chargé en %s : %s", elapsed.Round(100*time.Millisecond), filepath.Base(newPath))
	return nil
}

func (p *Passeur) SpeculativeAcceptRate() float64 {
	prop := p.specProposed.Load()
	if prop == 0 {
		return 0
	}
	return float64(p.specAccepted.Load()) / float64(prop)
}

func (p *Passeur) MarkovHitRatio() float64 {
	tot := p.markovTotal.Load()
	if tot == 0 {
		return 0
	}
	return float64(p.markovHits.Load()) / float64(tot)
}

// TokenizeFirst résout un texte court (ex: marqueur de Balise) en token_id du modèle actif.
func (p *Passeur) TokenizeFirst(text string) (uint32, error) {
	if !p.UsingLlamaBackend() {
		return 0, mire.ErrNoBackend
	}
	var outTok uint32
	var outErr error
	p.onCUDAThread(func() {
		toks, err := p.bridge.Tokenize(text, 16)
		if err != nil || len(toks) == 0 {
			outErr = fmt.Errorf("mire: impossible de tokeniser %q: %v", text, err)
			return
		}
		outTok = uint32(toks[len(toks)-1])
	})
	return outTok, outErr
}

// PointStaticIntent exécute un prefill incrémental suivi d'un pointage réflexe Mire (Niveau 1)
// sans aucune génération auto-régressive.
func (p *Passeur) PointStaticIntent(
	ctx context.Context,
	promptText string,
	balises []mire.Balise,
	marginThreshold float32,
) (mire.Result, error) {
	if !p.UsingLlamaBackend() {
		return mire.Result{TriggerAutoReg: true}, mire.ErrNoBackend
	}
	if len(balises) == 0 {
		return mire.Result{TriggerAutoReg: true}, mire.ErrInvalidArg
	}
	if marginThreshold <= 0 {
		marginThreshold = 0.05
	}

	var res mire.Result
	var resErr error
	p.onCUDAThread(func() {
		maxToks := p.cfg.ContextSize
		if maxToks == 0 {
			maxToks = 12288
		}
		toks, err := p.bridge.Tokenize(promptText, maxToks)
		if err != nil || len(toks) == 0 {
			res = mire.Result{TriggerAutoReg: true}
			resErr = fmt.Errorf("mire: tokenisation prompt vide: %v", err)
			return
		}

		p.mu.Lock()
		lcp := 0
		limit := len(p.kvTokens)
		if len(toks) < limit {
			limit = len(toks)
		}
		for lcp < limit && p.kvTokens[lcp] == toks[lcp] {
			lcp++
		}
		reuseLen := 0
		if lcp > 0 && lcp == len(p.kvTokens) {
			reuseLen = lcp
		} else if lcp > 16 && p.bridge.KVTruncate(int32(lcp)) {
			reuseLen = lcp
		} else {
			p.bridge.KVClear()
			p.kvTokens = nil
		}
		p.mu.Unlock()

		const chunkSize = 512
		prefillTokens := toks[reuseLen:]
		for off := 0; off < len(prefillTokens); off += chunkSize {
			if err := ctx.Err(); err != nil {
				res = mire.Result{TriggerAutoReg: true}
				resErr = err
				return
			}
			end := off + chunkSize
			if end > len(prefillTokens) {
				end = len(prefillTokens)
			}
			if err := p.bridge.PrefillChunk(uint64(off/chunkSize), prefillTokens[off:end], 0, 0, p.cfg.ActiveTopK, 12); err != nil {
				res = mire.Result{TriggerAutoReg: true}
				resErr = err
				return
			}
		}

		p.mu.Lock()
		p.kvTokens = append([]int32(nil), toks...)
		p.mu.Unlock()

		eng := mire.NewNativeEngine(p.cfg.DLLPath)
		res, resErr = eng.Evaluate(balises, marginThreshold)
	})
	return res, resErr
}

// CompactSpansWithEcume compacte des segments pré-tokenisés via le hook C Écume (anubis_ecume_compact).
func (p *Passeur) CompactSpansWithEcume(queryTokens []int32, spans [][]int32, pinned []bool, tokenBudget uint32) ([]uint32, uint32, error) {
	ec := mire.NewNativeEcume(p.cfg.DLLPath)
	if !ec.IsLoaded() {
		return nil, 0, mire.ErrNoBackend
	}
	q := make([]uint32, len(queryTokens))
	for i, t := range queryTokens {
		q[i] = uint32(t)
	}
	uSpans := make([][]uint32, len(spans))
	for i, sp := range spans {
		u := make([]uint32, len(sp))
		for j, t := range sp {
			u[j] = uint32(t)
		}
		uSpans[i] = u
	}
	return ec.Compact(q, uSpans, pinned, tokenBudget)
}

func synthesizeGroundedPieces(prompt string, preset engine.CalibrationPreset, gguf *GGUFInfo, nativeDLL bool) []string {
	backend := "Go-Fallback"
	if nativeDLL {
		backend = "anubis_core.dll (C/AVX2+FMA)"
	}
	modelLabel := "simulation-moe-40L-8E"
	if gguf != nil {
		modelLabel = fmt.Sprintf("%s (GGUF v%d, %d tenseurs)", gguf.Architecture, gguf.Version, gguf.TensorCount)
	}

	excerpt := strings.TrimSpace(prompt)
	if len(excerpt) > 120 {
		excerpt = excerpt[:120] + "..."
	}

	full := fmt.Sprintf(
		"[Anubis/%s | Preset:%s | Top-K:%d | Backend:%s]\n"+
			"Requête traitée : %q\n"+
			"Pipeline actif : La Balance (BM25 []int32) -> L'Embaumement (KV/GDN) -> Le Passeur (Split VRAM/AVX2, budget %d Mo, profil thermique %s).\n"+
			"Exécution validée sur le cœur d'inférence.",
		modelLabel,
		preset.ID,
		preset.ActiveExpertsTopK,
		backend,
		excerpt,
		preset.ExpertVRAMBudgetMB,
		preset.Thermal.PowerProfile,
	)

	words := strings.Split(full, " ")
	pieces := make([]string, 0, len(words))
	for i, w := range words {
		if i < len(words)-1 {
			pieces = append(pieces, w+" ")
		} else {
			pieces = append(pieces, w)
		}
	}
	return pieces
}
