package bench

import (
	"context"
	"fmt"
	"math"
	"time"

	"anubis/internal/balance"
	"anubis/internal/engine"
	"anubis/internal/passeur"
	"anubis/internal/presets"
)

// PromptCase représente un prompt étalon du harnais de non-régression (Section 13.4).
type PromptCase struct {
	ID       string
	Category string
	PresetID string
	Prompt   string
}

// SuiteResult synthétise l'exécution complète de la suite de bench.
type SuiteResult struct {
	SuiteName      string
	CasesRun       int
	AvgTTFTMs      float64
	AvgTokPerS     float64
	AvgCompactMs   float64
	PeakVRAMMB     float64
	Perplexity     float64
	SpecAcceptRate float64
	TotalDuration  time.Duration
}

// StandardSuite retourne les 10 prompts étalons spécifiés en Section 13.4.
func StandardSuite() []PromptCase {
	return []PromptCase{
		{ID: "go-01", Category: "code_go", PresetID: "code_go", Prompt: "Écris un ring buffer lock-free en Go avec atomic.Uint64 aligné cache line 64 octets."},
		{ID: "go-02", Category: "code_go", PresetID: "code_go", Prompt: "Implémente un appel syscall Windows avec runtime.Pinner pour passer un slice []int32 à une DLL C."},
		{ID: "ps-03", Category: "powershell", PresetID: "code_go", Prompt: "Script PowerShell 7 pour auditer le Working Set de tous les processus > 300 Mo."},
		{ID: "ps-04", Category: "powershell", PresetID: "code_go", Prompt: "Comment activer EcoQoS sur un PID cible via P/Invoke SetProcessInformation en C#/PowerShell ?"},
		{ID: "sec-05", Category: "cyber", PresetID: "cyber_audit", Prompt: "Durcis une configuration sshd_config Ubuntu 24.04 (clés Ed25519 uniquement, zéro mot de passe)."},
		{ID: "sec-06", Category: "cyber", PresetID: "cyber_audit", Prompt: "Explique comment détecter un dépassement de tampon heap lors d'un appel FFI non sécurisé."},
		{ID: "log-07", Category: "logique", PresetID: "deep_reason", Prompt: "Calcule la bande passante PCIe Gen3 x8 nécessaire pour transférer 2 experts MoE de 8 Mo par token à 15 tok/s."},
		{ID: "log-08", Category: "logique", PresetID: "deep_reason", Prompt: "Compare une éviction LRU pure et une éviction hybride alpha*LFU + (1-alpha)*LRU sous rafale de requêtes."},
		{ID: "fr-09", Category: "redaction_fr", PresetID: "silent_draft", Prompt: "Rédige un compte-rendu technique concis (5 lignes) sur l'intérêt du double buffering CUDA sur 4 Go de VRAM."},
		{ID: "fr-10", Category: "redaction_fr", PresetID: "silent_draft", Prompt: "Résume la séparation entre mémoire chaude (VRAM), tiède (RAM pinned) et froide (NVMe ANUBIS01)."},
	}
}

// RunStandard exécute la suite de 10 prompts et mesure TTFT, tok/s, compaction et pics VRAM.
func RunStandard(ctx context.Context, comp *balance.Compactor, pas *passeur.Passeur, pm *presets.Manager) (SuiteResult, error) {
	t0 := time.Now()
	cases := StandardSuite()

	var (
		sumTTFT    float64
		sumTokS    float64
		sumCompact float64
		peakVRAM   float64
	)

	for _, tc := range cases {
		p, ok := pm.Get(tc.PresetID)
		if !ok {
			p = pm.Active()
		}
		_, _, _ = pas.Preheat(p.PinnedExperts, p.ExpertVRAMBudgetMB)

		msgs := []balance.Message{
			{Role: "system", Content: p.SystemPrompt},
			{Role: "user", Content: tc.Prompt},
		}
		cr := comp.Compact(msgs, p.Compactor)
		res, err := pas.GenerateStream(ctx, cr.FlatTokens, tc.Prompt, p, 48, nil)
		if err != nil {
			return SuiteResult{}, fmt.Errorf("bench %s: %w", tc.ID, err)
		}

		st := pas.Stats()
		vramMB := float64(st.VRAMUsedBytes) / (1024 * 1024)
		if vramMB > peakVRAM {
			peakVRAM = vramMB
		}
		sumTTFT += res.TTFTMs
		sumTokS += res.DecodeTokPerS
		sumCompact += cr.DurationMs
	}

	n := float64(len(cases))
	stFinal := pas.Stats()
	ppl := math.Exp(stFinal.AvgNLL)
	return SuiteResult{
		SuiteName:      "standard",
		CasesRun:       len(cases),
		AvgTTFTMs:      sumTTFT / n,
		AvgTokPerS:     sumTokS / n,
		AvgCompactMs:   sumCompact / n,
		PeakVRAMMB:     peakVRAM,
		Perplexity:     ppl,
		SpecAcceptRate: pas.SpeculativeAcceptRate(),
		TotalDuration:  time.Since(t0),
	}, nil
}

// FormatReport retourne une sortie console concise et directement exploitable.
func FormatReport(r SuiteResult, flags engine.FeatureFlags) string {
	return fmt.Sprintf(
		"=== Anubis Bench [%s] (%d prompts) ===\n"+
			"  TTFT moyen        : %.3f ms\n"+
			"  Débit décodage    : %.1f tok/s\n"+
			"  Compaction BM25   : %.3f ms\n"+
			"  Pic VRAM experts  : %.1f Mo\n"+
			"  Perplexité (PPL)  : %.2f\n"+
			"  Speculative rate  : %.1f%% (prompt_lookup=%v)\n"+
			"  Durée totale      : %s\n",
		r.SuiteName, r.CasesRun,
		r.AvgTTFTMs, r.AvgTokPerS, r.AvgCompactMs, r.PeakVRAMMB, r.Perplexity,
		r.SpecAcceptRate*100, flags.ExpPromptLookup,
		r.TotalDuration.Round(time.Millisecond),
	)
}
