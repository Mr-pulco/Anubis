#ifndef ANUBIS_TYPES_H
#define ANUBIS_TYPES_H

#include <stdint.h>
#include <stddef.h>

#ifdef _WIN32
  #ifdef ANUBIS_BUILD_DLL
    #define ANUBIS_API __declspec(dllexport)
  #else
    #define ANUBIS_API __declspec(dllimport)
  #endif
#else
  #define ANUBIS_API __attribute__((visibility("default")))
#endif

#ifdef __cplusplus
extern "C" {
#endif

#define ANUBIS_MAGIC_HEADER 0x414E554249533031ULL /* "ANUBIS01" */
#define ANUBIS_PAGE_ALIGN   4096

/* Statuts de retour ABI */
typedef enum {
    ANUBIS_OK = 0,
    ANUBIS_ERR_INVALID_ARG = -1,
    ANUBIS_ERR_OOM_VRAM = -2,
    ANUBIS_ERR_OOM_RAM = -3,
    ANUBIS_ERR_CANCELLED = -4,
    ANUBIS_ERR_IO = -5,
    ANUBIS_ERR_NOT_INIT = -6,
    ANUBIS_ERR_NO_BACKEND = -7
} AnubisStatus;

/* Section 7: Bloc de tokens pré-tokenisé passé sans copie GC (via runtime.Pinner ou aréna) */
typedef struct {
    uint64_t chunk_id;
    int32_t* tokens;
    uint32_t token_count;
    uint32_t flags;      /* bit0=pinned_system, bit1=recent_queue, bit2=reinjected */
    float    bm25_score;
    uint32_t reserved;
} TokenChunk;

/* Section 3.2 & 7: Pool de double buffering VRAM/Pinned RAM */
typedef struct {
    uint64_t vram_buf_a;     /* CUdeviceptr (ou adresse host fallback) */
    uint64_t vram_buf_b;     /* CUdeviceptr (ou adresse host fallback) */
    void*    pinned_host_buf;/* Pinned DDR4 (cuMemAllocHost / _aligned_malloc) */
    size_t   buffer_bytes;
    int32_t  active_idx;     /* 0 = Buffer A, 1 = Buffer B */
    int32_t  cuda_enabled;
    void*    compute_stream; /* CUstream */
    void*    dma_stream;     /* CUstream */
} DoubleBufferPool;

/* Section 7 & 8: Descripteur d'un expert MoE en VRAM / RAM pinned */
typedef struct {
    uint32_t layer_id;
    uint32_t expert_id;
    uint8_t  in_vram;
    uint8_t  is_pinned_vram; /* Exclu de l'éviction LRU/LFU si == 1 */
    uint16_t reserved;
    uint32_t freq_window;
    uint64_t last_used_step;
    size_t   size_bytes;
    void*    host_ptr;       /* Pinned DDR4 */
    uint64_t device_ptr;     /* VRAM CUdeviceptr (0 si froid) */
} ExpertSlot;

/* Section 5 & 7: Requête de préchauffage déterministe */
typedef struct {
    uint32_t* expert_ids;    /* Paires encodées (layer<<16 | expert) */
    uint32_t  count;
    uint32_t  vram_budget_mb;
    volatile int32_t* cancel_token;
} PreheatRequest;

/* Configuration d'initialisation du Passeur */
typedef struct {
    uint32_t num_layers;
    uint32_t num_experts_per_layer;
    uint32_t active_top_k;
    uint32_t hidden_dim;
    uint32_t vram_budget_mb;
    uint32_t cpu_threads;
    uint32_t use_cuda;
    uint32_t double_buffer_mb;
} AnubisEngineConfig;

/* Télémétrie instantanée remontée par le cœur natif */
typedef struct {
    uint64_t total_tokens_decoded;
    uint32_t hot_experts_count;
    uint32_t pinned_experts_count;
    uint64_t hot_expert_hits;
    uint64_t cold_expert_cpu_runs;
    double   last_dma_bubble_ms;
    double   last_step_ms;
    uint64_t vram_used_bytes;
    uint64_t pinned_ram_bytes;
    uint64_t cuda_vram_total_bytes;
    uint64_t cuda_vram_free_bytes;
    int32_t  cuda_active;
    int32_t  avx2_active;
    int32_t  llama_active;
    int32_t  reserved;
    double   avg_nll;
} AnubisCoreStats;

/* API C plate exposée par anubis_core.dll (100% compatible Windows x64 syscall.LazyProc.Call) */
ANUBIS_API int32_t anubis_init(const AnubisEngineConfig* cfg);
ANUBIS_API int32_t anubis_shutdown(void);

/* Chargement d'un modèle .gguf réel via llama.dll (si présente) */
ANUBIS_API int32_t anubis_load_model(const char* model_path, const char* llama_dll_path,
                                     int32_t n_gpu_layers, uint32_t n_ctx, uint32_t n_threads);
ANUBIS_API int32_t anubis_unload_model(void);
ANUBIS_API int32_t anubis_tokenize(const char* text, int32_t* out_tokens, uint32_t max_tokens, uint32_t* out_count);
ANUBIS_API int32_t anubis_token_to_piece(int32_t token, char* out_buf, uint32_t buf_size, int32_t* out_len);
ANUBIS_API int32_t anubis_is_eos(int32_t token);
ANUBIS_API int32_t anubis_kv_clear(void);
ANUBIS_API int32_t anubis_kv_truncate(int32_t pos);
ANUBIS_API int32_t anubis_set_threads(uint32_t n_threads, uint32_t n_threads_batch);
ANUBIS_API int32_t anubis_set_lora(const char* lora_path, uint32_t scale_milli);
ANUBIS_API int32_t anubis_set_steering(const char* vec_path, int32_t alpha_milli);
ANUBIS_API int32_t anubis_set_grammar(const char* grammar_str);
ANUBIS_API int32_t anubis_state_save(const char* path);
ANUBIS_API int32_t anubis_state_load(const char* path);

/* Exécution prefill & decode */
ANUBIS_API int32_t anubis_prefill_chunk(const TokenChunk* chunk, uint32_t active_top_k, uint32_t cpu_threads);
ANUBIS_API int32_t anubis_decode_step(int32_t input_token, uint32_t active_top_k, uint32_t cpu_threads,
                                      uint32_t temperature_milli, uint32_t top_p_milli, int32_t* out_token);
ANUBIS_API int32_t anubis_decode_speculative(const int32_t* input_tokens, uint32_t count,
                                             uint32_t temperature_milli, uint32_t top_p_milli,
                                             uint32_t repeat_penalty_milli,
                                             int32_t* out_tokens, uint32_t* out_accepted);

/* Gestion des experts MoE & Double Buffering DMA */
ANUBIS_API int32_t anubis_preheat_experts(const PreheatRequest* req, uint32_t* out_promoted);
ANUBIS_API int32_t anubis_evict_cold_experts(uint64_t target_free_bytes, uint32_t alpha_lfu_milli);
ANUBIS_API int32_t anubis_decay_frequencies(void);

ANUBIS_API int32_t anubis_get_stats(AnubisCoreStats* out_stats);
ANUBIS_API int32_t anubis_set_vram_budget(uint32_t vram_budget_mb);

/* Calcul vectoriel AVX2 */
ANUBIS_API float   anubis_avx2_dot_f32(const float* a, const float* b, uint32_t n);

#ifdef __cplusplus
}
#endif

#endif /* ANUBIS_TYPES_H */
