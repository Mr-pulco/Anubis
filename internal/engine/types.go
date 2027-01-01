package engine

import "time"

// Flags pour TokenChunk (miroir anubis_types.h).
const (
	ChunkFlagPinnedSystem uint32 = 1 << 0
	ChunkFlagRecentQueue  uint32 = 1 << 1
	ChunkFlagReinjected   uint32 = 1 << 2
)

// TokenChunk représente un bloc pré-tokenisé ([]int32) manipulé par La Balance et Le Passeur.
type TokenChunk struct {
	ChunkID    uint64  `json:"chunk_id"`
	Tokens     []int32 `json:"tokens"`
	Flags      uint32  `json:"flags"`
	BM25Score  float32 `json:"bm25_score"`
	Role       string  `json:"role,omitempty"`
	RawText    string  `json:"raw_text,omitempty"`
	Partition  string  `json:"partition,omitempty"`
	CreatedAt  int64   `json:"created_at"`
	TokenCount uint32  `json:"token_count"`
}

// SamplingConfig définit les paramètres de décodage d'un profil.
type SamplingConfig struct {
	Temperature   float32 `json:"temperature"`
	TopP          float32 `json:"top_p"`
	TopK          int     `json:"top_k"`
	RepeatPenalty float32 `json:"repeat_penalty"`
}

// ToolsAndGrammarConfig contrôle le pruning d'outils et les grammaires GBNF.
type ToolsAndGrammarConfig struct {
	AllowedTools []string `json:"allowed_tools"`
	GrammarPath  string   `json:"grammar_path,omitempty"`
}

// AdaptersConfig gère les adaptateurs LoRA et vecteurs de steering à la volée.
type AdaptersConfig struct {
	LoRAPath       string  `json:"lora_path,omitempty"`
	LoRAScale      float32 `json:"lora_scale,omitempty"`
	SteeringVector string  `json:"steering_vector,omitempty"`
	SteeringAlpha  float32 `json:"steering_alpha,omitempty"`
}

// ThinkingPolicy contrôle le budget de réflexion interne et la sortie max.
type ThinkingPolicy struct {
	ThinkingBudgetTokens int `json:"thinking_budget_tokens"`
	MaxOutputTokens      int `json:"max_output_tokens"`
}

// CompactorPolicy configure le comportement de La Balance.
type CompactorPolicy struct {
	MaxContextTokens    int      `json:"max_context_tokens"`
	RecentTurnsKeep     int      `json:"recent_turns_keep"`
	ProtectedRegexes    []string `json:"protected_regexes"`
	EnableDoublePass    bool     `json:"enable_double_pass"`
	RAGPartitionID      string   `json:"rag_partition_id"`
	BM25K1              float64  `json:"bm25_k1"`
	BM25B               float64  `json:"bm25_b"`
	ChunkSizeTokens     int      `json:"chunk_size_tokens"`
}

// ThermalPolicy borne l'enveloppe thermique et énergétique (Section 13.1).
type ThermalPolicy struct {
	PowerProfile         string `json:"power_profile"` // silent, balanced, turbo
	MaxCPUThreads        int    `json:"max_cpu_threads"`
	MaxGPUTempC          int    `json:"max_gpu_temp_c"`
	MaxCPUTempC          int    `json:"max_cpu_temp_c"`
	PrefetchThrottleMs   int    `json:"prefetch_throttle_ms"`
}

// CalibrationPreset fusionne matériel (experts MoE, VRAM), comportement (system prompt, KV snapshot)
// et politique de compaction en une bascule atomique (Section 6).
type CalibrationPreset struct {
	ID                   string                `json:"id"`
	Name                 string                `json:"name"`
	Description          string                `json:"description"`
	SystemPrompt         string                `json:"system_prompt"`
	KVSnapshotPath       string                `json:"kv_snapshot_path,omitempty"`
	PreheatProfile       string                `json:"preheat_profile"`
	PinnedExperts        []uint32              `json:"pinned_experts"` // (layer<<16 | expert)
	ActiveExpertsTopK    uint32                `json:"active_experts_top_k"`
	MaxKVContextTokens   int                   `json:"max_kv_context_tokens"`
	ExpertVRAMBudgetMB   uint32                `json:"expert_vram_budget_mb"`
	Sampling             SamplingConfig        `json:"sampling"`
	ToolsAndGrammar      ToolsAndGrammarConfig `json:"tools_and_grammar"`
	Adapters             AdaptersConfig        `json:"adapters"`
	Thinking             ThinkingPolicy        `json:"thinking"`
	Compactor            CompactorPolicy       `json:"compactor"`
	RouterHints          []string              `json:"router_hints,omitempty"`
	Thermal              ThermalPolicy         `json:"thermal"`
}

// MemoryReclaimerConfig configure la libération et le verrouillage RAM au démarrage (Section 11).
type MemoryReclaimerConfig struct {
	Enabled             bool     `json:"enabled"`
	TargetFreeRAMMB     uint64   `json:"target_free_ram_mb"`
	LockModelMemory     bool     `json:"lock_model_memory"`
	EnableEcoQoS        bool     `json:"enable_eco_qos"`
	CapWorkingSetMB     uint64   `json:"cap_working_set_mb"`
	ProtectedProcesses  []string `json:"protected_processes"`
	TargetProcesses     []string `json:"target_processes"`
}

// FeatureFlags reflète la Section 15.5 (sécurité anti-sur-ingénierie).
type FeatureFlags struct {
	MVPMode             bool `json:"mvp_mode"`
	EnableReclaimer     bool `json:"enable_reclaimer"`
	EnablePreheat       bool `json:"enable_preheat"`
	EnablePresets       bool `json:"enable_presets"`
	EnableUI            bool `json:"enable_ui"`
	ExpPromptLookup     bool `json:"exp_prompt_lookup"`
	ExpMarkov           bool `json:"exp_markov"`
	ExpCoWBranching     bool `json:"exp_cow_branching"`
	ExpBitSlicing       bool `json:"exp_bit_slicing"`
	ExpDecayingKV       bool `json:"exp_decaying_kv"`
	ExpIdleCalibration  bool `json:"exp_idle_calibration"`
}

// PreheatPayload est le corps JSON de POST /v1/experts/preheat (Section 5).
type PreheatPayload struct {
	Mode         string `json:"mode"` // "profile" ou "free_text"
	Profile      string `json:"profile"`
	Text         string `json:"text"`
	VRAMBudgetMB uint32 `json:"vram_budget_mb"`
}

// TelemetrySnapshot représente un point de télémétrie diffusé en SSE et sur /metrics.
type TelemetrySnapshot struct {
	Timestamp              time.Time `json:"timestamp"`
	ActivePreset           string    `json:"active_preset"`
	PowerProfile           string    `json:"power_profile"`
	DecodeTokPerS          float64   `json:"decode_tok_per_s"`
	TTFTMs                 float64   `json:"ttft_ms"`
	CompactDurationMs      float64   `json:"compact_duration_ms"`
	PresetSwitchMs         float64   `json:"preset_switch_ms"`
	PreheatCycleMs         float64   `json:"preheat_cycle_ms"`
	DMABubbleMs            float64   `json:"dma_bubble_ms"`
	HotExpertHitRatio      float64   `json:"hot_expert_hit_ratio"`
	HotExpertsCount        uint32    `json:"hot_experts_count"`
	PinnedExpertsCount     uint32    `json:"pinned_experts_count"`
	VRAMUsedMB             float64   `json:"vram_used_mb"`
	VRAMTotalMB            float64   `json:"vram_total_mb"`
	VRAMBudgetMB           uint32    `json:"vram_budget_mb"`
	RAMUsedMB              float64   `json:"ram_used_mb"`
	RAMTotalMB             float64   `json:"ram_total_mb"`
	PinnedRAMMB            float64   `json:"pinned_ram_mb"`
	RAMReclaimedMB         float64   `json:"ram_reclaimed_mb"`
	ReclaimerStatus        string    `json:"reclaimer_status"`
	CPUTempC               float64   `json:"cpu_temp_c"`
	GPUTempC               float64   `json:"gpu_temp_c"`
	ThermalThrottled       bool      `json:"thermal_throttled"`
	SpeculativeAcceptRate  float64   `json:"speculative_accept_rate"`
	MarkovPrefetchHitRatio float64   `json:"markov_prefetch_hit_ratio"`
	CoWForkCount           uint64    `json:"cow_fork_count"`
	CUDAActive             bool      `json:"cuda_active"`
	AVX2Active             bool      `json:"avx2_active"`
	SillageActive          bool      `json:"sillage_active"`
	SillageOps             uint64    `json:"sillage_ops"`
	SillageSavedKB         float64   `json:"sillage_saved_kb"`
}
