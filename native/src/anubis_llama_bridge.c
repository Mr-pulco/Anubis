/*
 * Anubis llama.cpp Dynamic Bridge (llama.dll — ABI exacte b13800)
 * Moteur d'inférence 100% IN-PROCESS (zéro llama-server.exe) :
 *   - -cmoe : 100% couches denses/GDN/attention/KV en VRAM + experts MoE sur CPU (tensor_buft_overrides)
 *   - --load-mode none + use_extra_bufts=true (weight repacking AVX2)
 *   - -ctk q8_0 -ctv q8_0 -fa on -np 1
 *   - threads=7 (decode) / threads_batch=12 (prefill) + HIGH_PRIORITY_CLASS + CUDA_MODULE_LOADING=LAZY
 *   - Décodage spéculatif MTP in-process (blk.40 via LLAMA_CONTEXT_TYPE_MTP + llama_batch_ext + rollback GDN)
 */

#include "../include/anubis_types.h"
#include "../include/trame.h"
#include <stdint.h>
#include <stddef.h>
#include <stdbool.h>
#include <stdlib.h>
#include <string.h>
#include <math.h>
#include <stdio.h>

#ifdef _WIN32
  #define WIN32_LEAN_AND_MEAN
  #include <windows.h>
#endif

typedef struct llama_model        llama_model;
typedef struct llama_context      llama_context;
typedef struct llama_vocab        llama_vocab;
typedef struct llama_batch_ext    llama_batch_ext;
typedef struct llama_adapter_lora llama_adapter_lora;
typedef struct llama_sampler      llama_sampler;
typedef struct llama_memory_i*    llama_memory_t;
typedef int32_t                   llama_token;
typedef int32_t                   llama_pos;
typedef int32_t                   llama_seq_id;

typedef struct {
    llama_token id;
    float       logit;
    float       p;
} llama_token_data;

typedef struct {
    llama_token_data* data;
    size_t            size;
    int64_t           selected;
    bool              sorted;
} llama_token_data_array;

typedef struct {
    int32_t      n_tokens;
    llama_token* token;
    float*       embd;
    llama_pos*   pos;
    int32_t*     n_seq_id;
    llama_seq_id** seq_id;
    int8_t*      logits;
} llama_batch;

typedef struct {
    const float* data;
    size_t       n_rows;
    size_t       n_embd;
} llama_embd;

typedef struct {
    const char* pattern;
    void*       buft;
} llama_model_tensor_buft_override;

typedef struct {
    int32_t tag; /* 0 = INT */
    char    key[128];
    union {
        int64_t val_i64;
        double  val_f64;
        bool    val_bool;
        char    val_str[128];
    };
} llama_model_kv_override;

/* Layout binaire EXACT de struct llama_model_params (llama.cpp b13800) */
typedef struct {
    void*        devices;
    const llama_model_tensor_buft_override* tensor_buft_overrides;

    int32_t      n_gpu_layers;
    int32_t      split_mode;
    int32_t      load_mode;
    int32_t      lazy_mode;
    int32_t      main_gpu;

    const float* tensor_split;

    void*        progress_callback;
    void*        progress_callback_user_data;

    const void*  kv_overrides;

    bool         vocab_only;
    bool         check_tensors;
    bool         use_extra_bufts;
    bool         no_host;
    bool         no_alloc;
    bool         load_mtp;
} llama_model_params;

/* Layout binaire EXACT de struct llama_context_params (llama.cpp b13800) */
typedef struct {
    uint32_t     n_ctx;
    uint32_t     n_batch;
    uint32_t     n_ubatch;
    uint32_t     n_seq_max;
    uint32_t     n_rs_seq;
    uint32_t     n_outputs_max;
    uint32_t     n_outputs_max_per_seq;
    int32_t      n_threads;
    int32_t      n_threads_batch;

    int32_t      ctx_type;
    int32_t      rope_scaling_type;
    int32_t      pooling_type;
    int32_t      attention_type;
    int32_t      flash_attn_type;

    float        rope_freq_base;
    float        rope_freq_scale;
    float        yarn_ext_factor;
    float        yarn_attn_factor;
    float        yarn_beta_fast;
    float        yarn_beta_slow;
    uint32_t     yarn_orig_ctx;

    void*        cb_eval;
    void*        cb_eval_user_data;

    int32_t      type_k;
    int32_t      type_v;
    int32_t      type_act;

    size_t       moe_cache_size;
    float        moe_cache_cpu_share;
    size_t       moe_cache_host_size;

    const char*  kv_offload_dir;

    void*        abort_callback;
    void*        abort_callback_data;

    bool         embeddings;
    bool         offload_kqv;
    bool         no_perf;
    bool         op_offload;
    bool         swa_full;
    bool         kv_unified;

    void*        samplers;
    size_t       n_samplers;

    llama_context* ctx_other;
} llama_context_params;

typedef void                 (*ggml_log_callback)(int level, const char* text, void* user_data);
typedef void                 (*pfn_llama_log_set)(ggml_log_callback log_callback, void* user_data);
typedef void*                (*pfn_ggml_backend_cpu_buffer_type)(void);
typedef void                 (*pfn_llama_backend_init)(void);
typedef void                 (*pfn_llama_backend_free)(void);
typedef llama_model_params   (*pfn_llama_model_default_params)(void);
typedef llama_context_params (*pfn_llama_context_default_params)(void);
typedef llama_model*         (*pfn_llama_model_load_from_file)(const char* path, llama_model_params params);
typedef void                 (*pfn_llama_model_free)(llama_model* model);
typedef llama_context*       (*pfn_llama_init_from_model)(llama_model* model, llama_context_params params);
typedef void                 (*pfn_llama_free)(llama_context* ctx);
typedef const llama_vocab*   (*pfn_llama_model_get_vocab)(const llama_model* model);
typedef int32_t              (*pfn_llama_vocab_n_tokens)(const llama_vocab* vocab);
typedef llama_token          (*pfn_llama_vocab_eos)(const llama_vocab* vocab);
typedef bool                 (*pfn_llama_vocab_is_eog)(const llama_vocab* vocab, llama_token token);
typedef int32_t              (*pfn_llama_model_n_embd)(const llama_model* model);
typedef int32_t              (*pfn_llama_model_n_layer)(const llama_model* model);
typedef int32_t              (*pfn_llama_model_n_embd_nextn)(const llama_model* model);
typedef int32_t              (*pfn_llama_tokenize)(const llama_vocab* vocab, const char* text, int32_t text_len,
                                                   llama_token* tokens, int32_t n_tokens_max, bool add_special, bool parse_special);
typedef int32_t              (*pfn_llama_token_to_piece)(const llama_vocab* vocab, llama_token token,
                                                         char* buf, int32_t length, int32_t lstrip, bool special);
typedef llama_batch          (*pfn_llama_batch_get_one)(llama_token* tokens, int32_t n_tokens);
typedef llama_batch          (*pfn_llama_batch_init)(int32_t n_tokens, int32_t embd, int32_t n_seq_max);
typedef void                 (*pfn_llama_batch_free)(llama_batch batch);
typedef int32_t              (*pfn_llama_decode)(llama_context* ctx, llama_batch batch);
typedef float*               (*pfn_llama_get_logits_ith)(llama_context* ctx, int32_t i);
typedef int32_t              (*pfn_llama_mire_score_tokens)(llama_context* ctx, int32_t i, const int32_t* token_ids, uint32_t n_tokens, float* out_scores);
typedef const float*         (*pfn_llama_mire_get_hidden_ith)(llama_context* ctx, int32_t i, uint32_t* out_d_model);
typedef size_t               (*pfn_llama_state_get_size)(llama_context* ctx);
typedef size_t               (*pfn_llama_state_get_data)(llama_context* ctx, uint8_t* dst, size_t size);
typedef size_t               (*pfn_llama_state_set_data)(llama_context* ctx, const uint8_t* src, size_t size);
typedef llama_memory_t       (*pfn_llama_get_memory)(const llama_context* ctx);
typedef void                 (*pfn_llama_memory_clear)(llama_memory_t mem, bool data);
typedef bool                 (*pfn_llama_memory_seq_rm)(llama_memory_t mem, llama_seq_id seq_id, llama_pos p0, llama_pos p1);
typedef void                 (*pfn_llama_set_n_threads)(llama_context* ctx, int32_t n_threads, int32_t n_threads_batch);

/* MTP (NextN) C API */
typedef void                 (*pfn_llama_set_embeddings_nextn)(llama_context* ctx, bool value, bool masked);
typedef float*               (*pfn_llama_get_embeddings_nextn_ith)(llama_context* ctx, int32_t i);
typedef llama_batch_ext*     (*pfn_llama_batch_ext_init)(llama_context* ctx);
typedef void                 (*pfn_llama_batch_ext_free)(llama_batch_ext* batch);
typedef void                 (*pfn_llama_batch_ext_clear)(llama_batch_ext* batch);
typedef int32_t              (*pfn_llama_batch_ext_add_token)(llama_batch_ext* batch, llama_seq_id seq_id, llama_token id);
typedef bool                 (*pfn_llama_batch_ext_set_pos)(llama_batch_ext* batch, int32_t idx, const llama_pos* pos);
typedef bool                 (*pfn_llama_batch_ext_set_embd_state)(llama_batch_ext* batch, int32_t idx, llama_embd embd);
typedef bool                 (*pfn_llama_batch_ext_set_output_logits)(llama_batch_ext* batch, int32_t idx, bool value);
typedef int32_t              (*pfn_llama_process)(llama_context* ctx, int32_t type, llama_batch_ext* batch);

/* LoRA & GBNF Grammar C API */
typedef llama_adapter_lora*  (*pfn_llama_adapter_lora_init)(llama_model* model, const char* path_lora);
typedef void                 (*pfn_llama_adapter_lora_free)(llama_adapter_lora* adapter);
typedef int32_t              (*pfn_llama_set_adapters_lora)(llama_context* ctx, llama_adapter_lora** adapters, size_t n_adapters, float* scales);
typedef llama_sampler*       (*pfn_llama_sampler_init_grammar)(const llama_vocab* vocab, const char* grammar_str, const char* grammar_root);
typedef void                 (*pfn_llama_sampler_apply)(llama_sampler* smpl, llama_token_data_array* cur_p);
typedef void                 (*pfn_llama_sampler_accept)(llama_sampler* smpl, llama_token token);
typedef void                 (*pfn_llama_sampler_free)(llama_sampler* smpl);
typedef int                  (*pfn_llama_set_adapter_cvec)(llama_context* ctx, const float* data, size_t len, int32_t n_embd, int32_t il_start, int32_t il_end);
typedef int                  (*pfn_llama_sillage_get_stats)(uint64_t* out_decode_calls, uint64_t* out_kv_blocks, uint64_t* out_moe_touches);

typedef struct {
#ifdef _WIN32
    HMODULE lib;
#endif
    int active;
    int spec_disabled;
    int mtp_active;
    int32_t n_embd_nextn;
    llama_token mtp_draft_tok;
    int has_mtp_draft;
    int spec_miss_streak;
    int spec_cooldown;
    int spec_backoff;

    llama_model* model;
    llama_context* ctx;
    llama_context* ctx_mtp;
    llama_batch_ext* mtp_batch;
    const llama_vocab* vocab;
    int32_t n_vocab;
    llama_token eos_token;
    llama_token nl_token;
    llama_token nl2_token;
    llama_pos n_past;
    uint32_t prng;
    llama_token recent_gen[128];
    int recent_gen_len;
    int recent_gen_pos;
    llama_token ngram_hist[16384];
    int32_t ngram_len;
    int32_t ngram3_ht[65536];
    int32_t ngram2_ht[65536];
    llama_adapter_lora* lora_adapter;
    llama_sampler* grammar_smpl;
    llama_token_data* g_tok_data;
    double sum_nll;
    uint64_t nll_count;
    llama_model_tensor_buft_override cmoe_overrides[3];
    llama_model_kv_override kv_overrides[2];
    llama_batch spec_batch;
    int spec_batch_ready;

    pfn_llama_backend_init backend_init;
    pfn_llama_backend_free backend_free;
    pfn_llama_model_default_params model_default_params;
    pfn_llama_context_default_params ctx_default_params;
    pfn_llama_model_load_from_file model_load;
    pfn_llama_model_free model_free;
    pfn_llama_init_from_model init_from_model;
    pfn_llama_free ctx_free;
    pfn_llama_model_get_vocab get_vocab;
    pfn_llama_vocab_n_tokens vocab_n_tokens;
    pfn_llama_vocab_eos vocab_eos;
    pfn_llama_vocab_is_eog vocab_is_eog;
    pfn_llama_model_n_embd model_n_embd;
    pfn_llama_model_n_layer model_n_layer;
    pfn_llama_model_n_embd_nextn model_n_embd_nextn;
    pfn_llama_tokenize tokenize;
    pfn_llama_token_to_piece token_to_piece;
    pfn_llama_batch_get_one batch_get_one;
    pfn_llama_batch_init batch_init;
    pfn_llama_batch_free batch_free;
    pfn_llama_decode decode;
    pfn_llama_get_logits_ith get_logits_ith;
    pfn_llama_mire_score_tokens mire_score_tokens;
    pfn_llama_mire_get_hidden_ith mire_get_hidden_ith;
    pfn_llama_state_get_size state_get_size;
    pfn_llama_state_get_data state_get_data;
    pfn_llama_state_set_data state_set_data;
    pfn_llama_get_memory get_memory;
    pfn_llama_memory_clear memory_clear;
    pfn_llama_memory_seq_rm memory_seq_rm;
    pfn_llama_set_n_threads set_n_threads;

    pfn_llama_set_embeddings_nextn set_embeddings_nextn;
    pfn_llama_get_embeddings_nextn_ith get_embeddings_nextn_ith;
    pfn_llama_batch_ext_init batch_ext_init;
    pfn_llama_batch_ext_free batch_ext_free;
    pfn_llama_batch_ext_clear batch_ext_clear;
    pfn_llama_batch_ext_add_token batch_ext_add_token;
    pfn_llama_batch_ext_set_pos batch_ext_set_pos;
    pfn_llama_batch_ext_set_embd_state batch_ext_set_embd_state;
    pfn_llama_batch_ext_set_output_logits batch_ext_set_output_logits;
    pfn_llama_process process;

    pfn_llama_adapter_lora_init adapter_lora_init;
    pfn_llama_adapter_lora_free adapter_lora_free;
    pfn_llama_set_adapters_lora set_adapters_lora;
    pfn_llama_sampler_init_grammar sampler_init_grammar;
    pfn_llama_sampler_apply sampler_apply;
    pfn_llama_sampler_accept sampler_accept;
    pfn_llama_sampler_free sampler_free;
    pfn_llama_set_adapter_cvec set_adapter_cvec;
    pfn_llama_sillage_get_stats sillage_get_stats;
} LlamaBridge;

static LlamaBridge g_llama = {0};

int anubis_llama_is_active(void) {
    return g_llama.active;
}

void anubis_llama_unload(void) {
    if (g_llama.grammar_smpl && g_llama.sampler_free) {
        g_llama.sampler_free(g_llama.grammar_smpl);
        g_llama.grammar_smpl = NULL;
    }
    if (g_llama.g_tok_data) {
        free(g_llama.g_tok_data);
        g_llama.g_tok_data = NULL;
    }
    if (g_llama.lora_adapter && g_llama.adapter_lora_free) {
        if (g_llama.ctx && g_llama.set_adapters_lora) {
            g_llama.set_adapters_lora(g_llama.ctx, NULL, 0, NULL);
        }
        g_llama.adapter_lora_free(g_llama.lora_adapter);
        g_llama.lora_adapter = NULL;
    }
    if (g_llama.mtp_batch && g_llama.batch_ext_free) {
        g_llama.batch_ext_free(g_llama.mtp_batch);
        g_llama.mtp_batch = NULL;
    }
    if (g_llama.ctx_mtp && g_llama.ctx_free) {
        g_llama.ctx_free(g_llama.ctx_mtp);
        g_llama.ctx_mtp = NULL;
    }
    if (g_llama.spec_batch_ready && g_llama.batch_free) {
        g_llama.batch_free(g_llama.spec_batch);
        g_llama.spec_batch_ready = 0;
    }
    if (g_llama.ctx && g_llama.ctx_free) {
        g_llama.ctx_free(g_llama.ctx);
        g_llama.ctx = NULL;
    }
    if (g_llama.model && g_llama.model_free) {
        g_llama.model_free(g_llama.model);
        g_llama.model = NULL;
    }
    if (g_llama.backend_free) {
        g_llama.backend_free();
    }
#ifdef _WIN32
    if (g_llama.lib) {
        FreeLibrary(g_llama.lib);
        g_llama.lib = NULL;
    }
#endif
    memset(&g_llama, 0, sizeof(g_llama));
}

static void anubis_quiet_llama_log(int level, const char* text, void* user_data) {
    (void)user_data;
    if ((level == 3 || level == 4) && text) {
        fputs(text, stderr);
    }
}

static int32_t g_llama_load_mode = 0; /* 0 = NONE (RAM), 4 = DIRECT_IO (FILE_FLAG_NO_BUFFERING) */
static int32_t g_llama_expert_top_k = 6; /* 0 = défaut GGUF (8), sinon override expert_used_count */
static int32_t g_llama_vram_exp_layers = 1; /* Nombre de couches d'experts MoE gardées en VRAM CUDA0 */
static char    g_llama_cmoe_pat[64];

ANUBIS_API void anubis_llama_set_moe_tune(int32_t top_k, int32_t vram_exp_layers) {
    if (top_k < 0) top_k = 0;
    if (top_k > 16) top_k = 16;
    if (vram_exp_layers < 0) vram_exp_layers = 0;
    if (vram_exp_layers > 9) vram_exp_layers = 9;
    g_llama_expert_top_k = top_k;
    g_llama_vram_exp_layers = vram_exp_layers;
}

ANUBIS_API void anubis_llama_set_load_mode(int32_t load_mode) {
    g_llama_load_mode = load_mode;
}

int anubis_llama_load(const char* model_path, const char* llama_dll_path,
                      int32_t n_gpu_layers, uint32_t n_ctx, uint32_t n_threads) {
#ifndef _WIN32
    (void)model_path; (void)llama_dll_path; (void)n_gpu_layers; (void)n_ctx; (void)n_threads;
    return ANUBIS_ERR_NO_BACKEND;
#else
    if (!model_path || model_path[0] == '\0') return ANUBIS_ERR_INVALID_ARG;
    anubis_llama_unload();

    _putenv_s("CUDA_MODULE_LOADING", "LAZY");
    SetPriorityClass(GetCurrentProcess(), HIGH_PRIORITY_CLASS);
    /* Épingle les threads de calcul sur 1 thread logique par cœur physique (zéro contention SMT) */
    SYSTEM_INFO sysInfo;
    GetSystemInfo(&sysInfo);
    if (sysInfo.dwNumberOfProcessors >= 8 && (sysInfo.dwNumberOfProcessors % 2) == 0 && sysInfo.dwNumberOfProcessors <= 64) {
        DWORD_PTR physMask = 0;
        for (DWORD p = 0; p < sysInfo.dwNumberOfProcessors; p += 2) {
            physMask |= ((DWORD_PTR)1 << p);
        }
        SetProcessAffinityMask(GetCurrentProcess(), physMask);
    }

    const char* dll = (llama_dll_path && llama_dll_path[0] != '\0') ? llama_dll_path : "llama.dll";
    HMODULE h = LoadLibraryA(dll);
    if (!h) return ANUBIS_ERR_NO_BACKEND;

    g_llama.lib                  = h;
    g_llama.backend_init         = (pfn_llama_backend_init)GetProcAddress(h, "llama_backend_init");
    g_llama.backend_free         = (pfn_llama_backend_free)GetProcAddress(h, "llama_backend_free");
    g_llama.model_default_params = (pfn_llama_model_default_params)GetProcAddress(h, "llama_model_default_params");
    g_llama.ctx_default_params   = (pfn_llama_context_default_params)GetProcAddress(h, "llama_context_default_params");
    g_llama.model_load           = (pfn_llama_model_load_from_file)GetProcAddress(h, "llama_model_load_from_file");
    g_llama.model_free           = (pfn_llama_model_free)GetProcAddress(h, "llama_model_free");
    g_llama.init_from_model      = (pfn_llama_init_from_model)GetProcAddress(h, "llama_init_from_model");
    g_llama.ctx_free             = (pfn_llama_free)GetProcAddress(h, "llama_free");
    g_llama.get_vocab            = (pfn_llama_model_get_vocab)GetProcAddress(h, "llama_model_get_vocab");
    g_llama.vocab_n_tokens       = (pfn_llama_vocab_n_tokens)GetProcAddress(h, "llama_vocab_n_tokens");
    g_llama.vocab_eos            = (pfn_llama_vocab_eos)GetProcAddress(h, "llama_vocab_eos");
    g_llama.vocab_is_eog         = (pfn_llama_vocab_is_eog)GetProcAddress(h, "llama_vocab_is_eog");
    g_llama.model_n_embd         = (pfn_llama_model_n_embd)GetProcAddress(h, "llama_model_n_embd");
    g_llama.model_n_layer        = (pfn_llama_model_n_layer)GetProcAddress(h, "llama_model_n_layer");
    g_llama.model_n_embd_nextn   = (pfn_llama_model_n_embd_nextn)GetProcAddress(h, "llama_model_n_embd_nextn");
    pfn_llama_model_n_embd fn_n_layer_nextn = (pfn_llama_model_n_embd)GetProcAddress(h, "llama_model_n_layer_nextn");
    pfn_llama_model_n_embd fn_n_embd_out    = (pfn_llama_model_n_embd)GetProcAddress(h, "llama_model_n_embd_out");
    g_llama.tokenize             = (pfn_llama_tokenize)GetProcAddress(h, "llama_tokenize");
    g_llama.token_to_piece       = (pfn_llama_token_to_piece)GetProcAddress(h, "llama_token_to_piece");
    g_llama.batch_get_one        = (pfn_llama_batch_get_one)GetProcAddress(h, "llama_batch_get_one");
    g_llama.batch_init           = (pfn_llama_batch_init)GetProcAddress(h, "llama_batch_init");
    g_llama.batch_free           = (pfn_llama_batch_free)GetProcAddress(h, "llama_batch_free");
    g_llama.decode               = (pfn_llama_decode)GetProcAddress(h, "llama_decode");
    g_llama.get_logits_ith       = (pfn_llama_get_logits_ith)GetProcAddress(h, "llama_get_logits_ith");
    HMODULE hMire = GetModuleHandleA("llama_unsloth.dll");
    if (!hMire) hMire = h;
    g_llama.mire_score_tokens    = (pfn_llama_mire_score_tokens)GetProcAddress(hMire, "llama_mire_score_tokens");
    g_llama.mire_get_hidden_ith  = (pfn_llama_mire_get_hidden_ith)GetProcAddress(hMire, "llama_mire_get_hidden_ith");
    g_llama.state_get_size       = (pfn_llama_state_get_size)GetProcAddress(h, "llama_state_get_size");
    g_llama.state_get_data       = (pfn_llama_state_get_data)GetProcAddress(h, "llama_state_get_data");
    g_llama.state_set_data       = (pfn_llama_state_set_data)GetProcAddress(h, "llama_state_set_data");
    g_llama.get_memory           = (pfn_llama_get_memory)GetProcAddress(h, "llama_get_memory");
    g_llama.memory_clear         = (pfn_llama_memory_clear)GetProcAddress(h, "llama_memory_clear");
    g_llama.memory_seq_rm        = (pfn_llama_memory_seq_rm)GetProcAddress(h, "llama_memory_seq_rm");
    g_llama.set_n_threads        = (pfn_llama_set_n_threads)GetProcAddress(h, "llama_set_n_threads");

    g_llama.set_embeddings_nextn        = (pfn_llama_set_embeddings_nextn)GetProcAddress(h, "llama_set_embeddings_nextn");
    g_llama.get_embeddings_nextn_ith    = (pfn_llama_get_embeddings_nextn_ith)GetProcAddress(h, "llama_get_embeddings_nextn_ith");
    g_llama.batch_ext_init              = (pfn_llama_batch_ext_init)GetProcAddress(h, "llama_batch_ext_init");
    g_llama.batch_ext_free              = (pfn_llama_batch_ext_free)GetProcAddress(h, "llama_batch_ext_free");
    g_llama.batch_ext_clear             = (pfn_llama_batch_ext_clear)GetProcAddress(h, "llama_batch_ext_clear");
    g_llama.batch_ext_add_token         = (pfn_llama_batch_ext_add_token)GetProcAddress(h, "llama_batch_ext_add_token");
    g_llama.batch_ext_set_pos           = (pfn_llama_batch_ext_set_pos)GetProcAddress(h, "llama_batch_ext_set_pos");
    g_llama.batch_ext_set_embd_state    = (pfn_llama_batch_ext_set_embd_state)GetProcAddress(h, "llama_batch_ext_set_embd_state");
    g_llama.batch_ext_set_output_logits = (pfn_llama_batch_ext_set_output_logits)GetProcAddress(h, "llama_batch_ext_set_output_logits");
    g_llama.process                     = (pfn_llama_process)GetProcAddress(h, "llama_process");

    g_llama.adapter_lora_init           = (pfn_llama_adapter_lora_init)GetProcAddress(h, "llama_adapter_lora_init");
    g_llama.adapter_lora_free           = (pfn_llama_adapter_lora_free)GetProcAddress(h, "llama_adapter_lora_free");
    g_llama.set_adapters_lora           = (pfn_llama_set_adapters_lora)GetProcAddress(h, "llama_set_adapters_lora");
    g_llama.sampler_init_grammar        = (pfn_llama_sampler_init_grammar)GetProcAddress(h, "llama_sampler_init_grammar");
    g_llama.sampler_apply               = (pfn_llama_sampler_apply)GetProcAddress(h, "llama_sampler_apply");
    g_llama.sampler_accept              = (pfn_llama_sampler_accept)GetProcAddress(h, "llama_sampler_accept");
    g_llama.sampler_free                = (pfn_llama_sampler_free)GetProcAddress(h, "llama_sampler_free");
    g_llama.set_adapter_cvec            = (pfn_llama_set_adapter_cvec)GetProcAddress(h, "llama_set_adapter_cvec");
    g_llama.sillage_get_stats           = (pfn_llama_sillage_get_stats)GetProcAddress(h, "llama_sillage_get_stats");

    if (!g_llama.backend_init || !g_llama.model_default_params || !g_llama.ctx_default_params ||
        !g_llama.model_load || !g_llama.init_from_model || !g_llama.get_vocab ||
        !g_llama.tokenize || !g_llama.token_to_piece || !g_llama.batch_get_one ||
        !g_llama.decode || !g_llama.get_logits_ith) {
        anubis_llama_unload();
        return ANUBIS_ERR_NO_BACKEND;
    }

    pfn_llama_log_set fn_log_set = (pfn_llama_log_set)GetProcAddress(h, "llama_log_set");
    if (fn_log_set) {
        fn_log_set(anubis_quiet_llama_log, NULL);
    }

    g_llama.backend_init();

    llama_model_params mparams = g_llama.model_default_params();
    mparams.load_mode = g_llama_load_mode; /* 0=NONE ou 4=DIRECT_IO */
    mparams.use_extra_bufts = true;
    mparams.load_mtp = true;

    if (g_llama_expert_top_k > 0) {
        memset(g_llama.kv_overrides, 0, sizeof(g_llama.kv_overrides));
        g_llama.kv_overrides[0].tag = 0; /* LLAMA_KV_OVERRIDE_TYPE_INT */
        snprintf(g_llama.kv_overrides[0].key, sizeof(g_llama.kv_overrides[0].key), "qwen4exp.expert_used_count");
        g_llama.kv_overrides[0].val_i64 = (int64_t)g_llama_expert_top_k;
        mparams.kv_overrides = g_llama.kv_overrides;
    } else {
        mparams.kv_overrides = NULL;
    }

    void* cpu_buft = NULL;
    HMODULE hBase = GetModuleHandleA("ggml-base.dll");
    if (hBase) {
        pfn_ggml_backend_cpu_buffer_type fnCpuBuft =
            (pfn_ggml_backend_cpu_buffer_type)GetProcAddress(hBase, "ggml_backend_cpu_buffer_type");
        if (fnCpuBuft) cpu_buft = fnCpuBuft();
    }

    if (n_gpu_layers < 0 && cpu_buft != NULL) {
        if (g_llama_vram_exp_layers <= 0) {
            snprintf(g_llama_cmoe_pat, sizeof(g_llama_cmoe_pat), "\\.ffn_.*_exps\\.");
        } else {
            snprintf(g_llama_cmoe_pat, sizeof(g_llama_cmoe_pat),
                     "blk\\.([%d-9]|[1-9][0-9])\\.ffn_.*_exps\\.", g_llama_vram_exp_layers);
        }
        g_llama.cmoe_overrides[0].pattern = g_llama_cmoe_pat;
        g_llama.cmoe_overrides[0].buft    = cpu_buft;
        g_llama.cmoe_overrides[1].pattern = NULL;
        g_llama.cmoe_overrides[1].buft    = NULL;
        g_llama.cmoe_overrides[2].pattern = NULL;
        g_llama.cmoe_overrides[2].buft    = NULL;
        mparams.tensor_buft_overrides = g_llama.cmoe_overrides;
        mparams.n_gpu_layers = -1;
    } else {
        mparams.n_gpu_layers = n_gpu_layers;
    }

    g_llama.model = g_llama.model_load(model_path, mparams);
    if (!g_llama.model && mparams.load_mode != 0) {
        mparams.load_mode = 0; /* Repli automatique sur chargement standard si DIRECT_IO échoue */
        g_llama.model = g_llama.model_load(model_path, mparams);
    }
    if (!g_llama.model) {
        anubis_llama_unload();
        return ANUBIS_ERR_IO;
    }

    int32_t embd_nextn = g_llama.model_n_embd_nextn ? g_llama.model_n_embd_nextn(g_llama.model) : 0;
    if (embd_nextn == 0 && fn_n_layer_nextn && fn_n_layer_nextn(g_llama.model) > 0) {
        embd_nextn = fn_n_embd_out ? fn_n_embd_out(g_llama.model)
                                   : (g_llama.model_n_embd ? g_llama.model_n_embd(g_llama.model) : 0);
    }

    llama_context_params cparams = g_llama.ctx_default_params();
    cparams.n_ctx = n_ctx > 0 ? n_ctx : 12288;
    cparams.n_batch = 512;
    cparams.n_ubatch = 512;
    cparams.n_seq_max = 1;
    cparams.n_rs_seq = (embd_nextn > 0) ? 2 : 0; /* 2 snapshots GDN uniquement si MTP actif */
    cparams.n_threads = n_threads > 0 ? (int32_t)n_threads : 8;
    cparams.n_threads_batch = 12; /* 12 threads SMT Ryzen 9 pour prefill/batch spéculatif rapide */
    cparams.flash_attn_type = 1;
    cparams.type_k = 8;
    cparams.type_v = 8;
    cparams.offload_kqv = true;
    cparams.op_offload = true;
    cparams.moe_cache_size = 0;

#ifdef _WIN32
    SetThreadPriority(GetCurrentThread(), THREAD_PRIORITY_HIGHEST);
#endif

    g_llama.ctx = g_llama.init_from_model(g_llama.model, cparams);
    if (!g_llama.ctx) {
        anubis_llama_unload();
        return ANUBIS_ERR_OOM_VRAM;
    }

    /* Initialisation du contexte MTP in-process (blk.40, mémoire partagée avec ctx) */
    if (embd_nextn > 0 && g_llama.set_embeddings_nextn && g_llama.get_embeddings_nextn_ith &&
        g_llama.batch_ext_init && g_llama.batch_ext_clear && g_llama.batch_ext_add_token &&
        g_llama.batch_ext_set_pos && g_llama.batch_ext_set_embd_state &&
        g_llama.batch_ext_set_output_logits && g_llama.process) {

        llama_context_params mctx = g_llama.ctx_default_params();
        mctx.ctx_type = 1; /* LLAMA_CONTEXT_TYPE_MTP */
        mctx.ctx_other = g_llama.ctx;
        mctx.n_ctx = cparams.n_ctx;
        mctx.n_batch = 16;
        mctx.n_ubatch = 16;
        mctx.n_seq_max = 1;
        mctx.n_rs_seq = 0;
        mctx.n_threads = cparams.n_threads;
        mctx.n_threads_batch = cparams.n_threads;
        mctx.flash_attn_type = 1;
        mctx.type_k = 8;
        mctx.type_v = 8;
        mctx.offload_kqv = true; /* Indispensable pour la vitesse MTP sur GPU */
        mctx.op_offload = true;

        g_llama.ctx_mtp = g_llama.init_from_model(g_llama.model, mctx);
        if (g_llama.ctx_mtp) {
            g_llama.mtp_batch = g_llama.batch_ext_init(g_llama.ctx_mtp);
            if (g_llama.mtp_batch) {
                g_llama.set_embeddings_nextn(g_llama.ctx, true, true);
                g_llama.set_embeddings_nextn(g_llama.ctx_mtp, true, true);
                g_llama.n_embd_nextn = embd_nextn;
                g_llama.mtp_active = 1;
            }
        }
    }

    g_llama.vocab = g_llama.get_vocab(g_llama.model);
    g_llama.n_vocab = g_llama.vocab_n_tokens ? g_llama.vocab_n_tokens(g_llama.vocab) : 32000;
    g_llama.eos_token = g_llama.vocab_eos ? g_llama.vocab_eos(g_llama.vocab) : 2;
    g_llama.nl_token = -1;
    g_llama.nl2_token = -1;
    {
        llama_token tmp[4];
        if (g_llama.tokenize(g_llama.vocab, "\n", 1, tmp, 4, false, false) == 1) g_llama.nl_token = tmp[0];
        if (g_llama.tokenize(g_llama.vocab, "\n\n", 2, tmp, 4, false, false) == 1) g_llama.nl2_token = tmp[0];
    }
    g_llama.n_past = 0;
    g_llama.has_mtp_draft = 0;
    g_llama.spec_miss_streak = 0;
    g_llama.spec_cooldown = 0;
    g_llama.spec_backoff = 16;
    g_llama.spec_disabled = (cparams.n_rs_seq == 0) ? 1 : 0;
    g_llama.prng = 0x51A7BEEFu;
    if (g_llama.batch_init) {
        g_llama.spec_batch = g_llama.batch_init(8, 0, 1);
        g_llama.spec_batch_ready = 1;
    }
    g_llama.active = 1;
    return ANUBIS_OK;
#endif
}

int anubis_llama_tokenize(const char* text, int32_t* out_tokens, uint32_t max_tokens, uint32_t* out_count) {
    if (!g_llama.active || !text || !out_tokens || !out_count) return ANUBIS_ERR_NO_BACKEND;
    int32_t n = g_llama.tokenize(g_llama.vocab, text, (int32_t)strlen(text), out_tokens, (int32_t)max_tokens, true, true);
    if (n < 0) return ANUBIS_ERR_OOM_RAM;
    *out_count = (uint32_t)n;
    return ANUBIS_OK;
}

int anubis_llama_token_to_piece(int32_t token, char* out_buf, uint32_t buf_size, int32_t* out_len) {
    if (!g_llama.active || !out_buf || buf_size == 0) return ANUBIS_ERR_NO_BACKEND;
    int32_t n = g_llama.token_to_piece(g_llama.vocab, token, out_buf, (int32_t)buf_size - 1, 0, false);
    if (n < 0) n = 0;
    out_buf[n] = '\0';
    if (out_len) *out_len = n;
    return ANUBIS_OK;
}

int anubis_llama_is_eos(int32_t token) {
    if (!g_llama.active) return 0;
    if (g_llama.vocab_is_eog) {
        return g_llama.vocab_is_eog(g_llama.vocab, token) ? 1 : 0;
    }
    return token == g_llama.eos_token ? 1 : 0;
}

int anubis_llama_kv_clear(void) {
    if (!g_llama.active) return ANUBIS_ERR_NO_BACKEND;
    if (g_llama.get_memory && g_llama.memory_clear) {
        llama_memory_t mem = g_llama.get_memory(g_llama.ctx);
        if (mem) g_llama.memory_clear(mem, true);
        if (g_llama.ctx_mtp) {
            llama_memory_t mmem = g_llama.get_memory(g_llama.ctx_mtp);
            if (mmem) g_llama.memory_clear(mmem, true);
        }
    }
    g_llama.n_past = 0;
    g_llama.has_mtp_draft = 0;
    g_llama.spec_miss_streak = 0;
    g_llama.spec_cooldown = 0;
    g_llama.spec_backoff = 16;
    g_llama.recent_gen_len = 0;
    g_llama.recent_gen_pos = 0;
    g_llama.ngram_len = 0;
    memset(g_llama.ngram3_ht, 0, sizeof(g_llama.ngram3_ht));
    memset(g_llama.ngram2_ht, 0, sizeof(g_llama.ngram2_ht));
    g_llama.sum_nll = 0.0;
    g_llama.nll_count = 0;
    return ANUBIS_OK;
}

int anubis_llama_kv_truncate(int32_t pos) {
    if (!g_llama.active || !g_llama.get_memory || !g_llama.memory_seq_rm) return ANUBIS_ERR_NO_BACKEND;
    if (pos <= 0) return anubis_llama_kv_clear();
    llama_memory_t mem = g_llama.get_memory(g_llama.ctx);
    if (!mem || !g_llama.memory_seq_rm(mem, 0, (llama_pos)pos, -1)) {
        return ANUBIS_ERR_IO;
    }
    g_llama.n_past = (llama_pos)pos;
    g_llama.has_mtp_draft = 0;
    g_llama.spec_miss_streak = 0;
    g_llama.spec_cooldown = 0;
    g_llama.spec_backoff = 16;
    return ANUBIS_OK;
}

int anubis_llama_set_threads(uint32_t n_threads, uint32_t n_threads_batch) {
    if (!g_llama.active || !g_llama.set_n_threads) return ANUBIS_ERR_NO_BACKEND;
    int32_t t = n_threads > 0 ? (int32_t)n_threads : 7;
    int32_t tb = n_threads_batch > 0 ? (int32_t)n_threads_batch : 12;
    g_llama.set_n_threads(g_llama.ctx, t, tb);
    if (g_llama.ctx_mtp) {
        g_llama.set_n_threads(g_llama.ctx_mtp, t, t);
    }
    return ANUBIS_OK;
}

int anubis_llama_set_lora(const char* lora_path, uint32_t scale_milli) {
    if (!g_llama.active || !g_llama.set_adapters_lora) return ANUBIS_ERR_NO_BACKEND;
    if (g_llama.lora_adapter) {
        g_llama.set_adapters_lora(g_llama.ctx, NULL, 0, NULL);
        if (g_llama.adapter_lora_free) g_llama.adapter_lora_free(g_llama.lora_adapter);
        g_llama.lora_adapter = NULL;
    }
    if (!lora_path || lora_path[0] == '\0') {
        return ANUBIS_OK;
    }
    if (!g_llama.adapter_lora_init) return ANUBIS_ERR_NO_BACKEND;
    g_llama.lora_adapter = g_llama.adapter_lora_init(g_llama.model, lora_path);
    if (!g_llama.lora_adapter) return ANUBIS_ERR_IO;
    float scale = scale_milli > 0 ? ((float)scale_milli / 1000.0f) : 1.0f;
    if (g_llama.set_adapters_lora(g_llama.ctx, &g_llama.lora_adapter, 1, &scale) != 0) {
        return ANUBIS_ERR_IO;
    }
    return ANUBIS_OK;
}

int anubis_llama_set_steering(const char* vec_path, int32_t alpha_milli) {
    if (!g_llama.active || !g_llama.set_adapter_cvec) return ANUBIS_ERR_NO_BACKEND;
    if (!vec_path || vec_path[0] == '\0') {
        g_llama.set_adapter_cvec(g_llama.ctx, NULL, 0, 0, 0, 0);
        return ANUBIS_OK;
    }
    if (!g_llama.model_n_embd || !g_llama.model_n_layer) return ANUBIS_ERR_NO_BACKEND;
    int32_t n_embd = g_llama.model_n_embd(g_llama.model);
    int32_t n_layer = g_llama.model_n_layer(g_llama.model);
    if (n_embd <= 0 || n_layer <= 0) return ANUBIS_ERR_INVALID_ARG;

    FILE* f = fopen(vec_path, "rb");
    if (!f) return ANUBIS_ERR_IO;
    fseek(f, 0, SEEK_END);
    long fsz = ftell(f);
    fseek(f, 0, SEEK_SET);
    if (fsz <= 0 || (fsz % (long)sizeof(float)) != 0) {
        fclose(f);
        return ANUBIS_ERR_IO;
    }
    size_t n_floats = (size_t)fsz / sizeof(float);
    float* data = (float*)malloc((size_t)fsz);
    if (!data) {
        fclose(f);
        return ANUBIS_ERR_OOM_RAM;
    }
    size_t rd = fread(data, sizeof(float), n_floats, f);
    fclose(f);
    if (rd != n_floats) {
        free(data);
        return ANUBIS_ERR_IO;
    }

    float alpha = (alpha_milli != 0) ? ((float)alpha_milli / 1000.0f) : 1.0f;
    if (alpha != 1.0f) {
        for (size_t i = 0; i < n_floats; ++i) {
            data[i] *= alpha;
        }
    }

    int32_t n_rows = (int32_t)(n_floats / (size_t)n_embd);
    int32_t il_start = 1;
    int32_t il_end = il_start + n_rows - 1;
    if (il_end >= n_layer) il_end = n_layer - 1;
    int rc = g_llama.set_adapter_cvec(g_llama.ctx, data, n_floats, n_embd, il_start, il_end);
    free(data);
    return rc == 0 ? ANUBIS_OK : ANUBIS_ERR_INVALID_ARG;
}

int anubis_llama_set_grammar(const char* grammar_str) {
    if (!g_llama.active) return ANUBIS_ERR_NO_BACKEND;
    if (g_llama.grammar_smpl && g_llama.sampler_free) {
        g_llama.sampler_free(g_llama.grammar_smpl);
        g_llama.grammar_smpl = NULL;
    }
    if (!grammar_str || grammar_str[0] == '\0') {
        return ANUBIS_OK;
    }
    if (!g_llama.sampler_init_grammar || !g_llama.sampler_apply || !g_llama.sampler_accept) {
        return ANUBIS_ERR_NO_BACKEND;
    }
    g_llama.grammar_smpl = g_llama.sampler_init_grammar(g_llama.vocab, grammar_str, "root");
    if (!g_llama.grammar_smpl) return ANUBIS_ERR_INVALID_ARG;
    if (!g_llama.g_tok_data) {
        g_llama.g_tok_data = (llama_token_data*)malloc((size_t)g_llama.n_vocab * sizeof(llama_token_data));
    }
    return ANUBIS_OK;
}

int anubis_llama_prefill(const int32_t* tokens, uint32_t count) {
    if (!g_llama.active || !tokens || count == 0) return ANUBIS_ERR_NO_BACKEND;
    llama_batch batch = g_llama.batch_get_one((llama_token*)tokens, (int32_t)count);
    if (g_llama.decode(g_llama.ctx, batch) != 0) {
        return ANUBIS_ERR_OOM_VRAM;
    }
    g_llama.n_past += (llama_pos)count;
    g_llama.has_mtp_draft = 0;
    g_llama.recent_gen_len = 0;
    g_llama.recent_gen_pos = 0;
    for (uint32_t i = 0; i < count; ++i) {
        if (g_llama.ngram_len >= 16384) {
            memmove(g_llama.ngram_hist, g_llama.ngram_hist + 8192, 8192 * sizeof(llama_token));
            g_llama.ngram_len = 8192;
            memset(g_llama.ngram3_ht, 0, sizeof(g_llama.ngram3_ht));
            memset(g_llama.ngram2_ht, 0, sizeof(g_llama.ngram2_ht));
            for (int32_t k = 1; k < g_llama.ngram_len; ++k) {
                uint32_t h2 = ((uint32_t)g_llama.ngram_hist[k - 1] * 2654435761u ^ (uint32_t)g_llama.ngram_hist[k] * 2246822519u) & 0xFFFFu;
                g_llama.ngram2_ht[h2] = k + 1;
                if (k >= 2) {
                    uint32_t h3 = (h2 * 1315423911u ^ (uint32_t)g_llama.ngram_hist[k - 2] * 3266489917u) & 0xFFFFu;
                    g_llama.ngram3_ht[h3] = k + 1;
                }
            }
        }
        int32_t n = g_llama.ngram_len;
        g_llama.ngram_hist[n] = tokens[i];
        g_llama.ngram_len = n + 1;
        if (n >= 1) {
            uint32_t h2 = ((uint32_t)g_llama.ngram_hist[n - 1] * 2654435761u ^ (uint32_t)tokens[i] * 2246822519u) & 0xFFFFu;
            g_llama.ngram2_ht[h2] = n + 1;
        }
        if (n >= 2) {
            uint32_t h3 = (((uint32_t)g_llama.ngram_hist[n - 1] * 2654435761u ^ (uint32_t)tokens[i] * 2246822519u) * 1315423911u ^ (uint32_t)g_llama.ngram_hist[n - 2] * 3266489917u) & 0xFFFFu;
            g_llama.ngram3_ht[h3] = n + 1;
        }
    }
    return ANUBIS_OK;
}

static uint32_t llama_rand(uint32_t* s) {
    uint32_t x = *s;
    x ^= x << 13;
    x ^= x >> 17;
    x ^= x << 5;
    *s = x;
    return x;
}

static void ngram_record_token(llama_token tok) {
    if (g_llama.ngram_len >= 16384) {
        memmove(g_llama.ngram_hist, g_llama.ngram_hist + 8192, 8192 * sizeof(llama_token));
        g_llama.ngram_len = 8192;
        memset(g_llama.ngram3_ht, 0, sizeof(g_llama.ngram3_ht));
        memset(g_llama.ngram2_ht, 0, sizeof(g_llama.ngram2_ht));
        for (int32_t k = 1; k < g_llama.ngram_len; ++k) {
            uint32_t h2 = ((uint32_t)g_llama.ngram_hist[k - 1] * 2654435761u ^ (uint32_t)g_llama.ngram_hist[k] * 2246822519u) & 0xFFFFu;
            g_llama.ngram2_ht[h2] = k + 1;
            if (k >= 2) {
                uint32_t h3 = (h2 * 1315423911u ^ (uint32_t)g_llama.ngram_hist[k - 2] * 3266489917u) & 0xFFFFu;
                g_llama.ngram3_ht[h3] = k + 1;
            }
        }
    }
    int32_t n = g_llama.ngram_len;
    g_llama.ngram_hist[n] = tok;
    g_llama.ngram_len = n + 1;
    if (n >= 1) {
        uint32_t h2 = ((uint32_t)g_llama.ngram_hist[n - 1] * 2654435761u ^ (uint32_t)tok * 2246822519u) & 0xFFFFu;
        g_llama.ngram2_ht[h2] = n + 1;
    }
    if (n >= 2) {
        uint32_t h3 = (((uint32_t)g_llama.ngram_hist[n - 1] * 2654435761u ^ (uint32_t)tok * 2246822519u) * 1315423911u ^ (uint32_t)g_llama.ngram_hist[n - 2] * 3266489917u) & 0xFFFFu;
        g_llama.ngram3_ht[h3] = n + 1;
    }
}

static uint32_t ngram_lookup_draft(llama_token t2, llama_token t1, llama_token t0, int32_t* out, uint32_t max_draft) {
    int32_t n = g_llama.ngram_len;
    if (n < 5 || max_draft == 0) return 0;

    /* 4-gram strict haute confiance : indexé par 3-gram, vérifié sur 4 tokens consécutifs exacts */
    uint32_t h2 = ((uint32_t)t1 * 2654435761u ^ (uint32_t)t0 * 2246822519u) & 0xFFFFu;
    uint32_t h3 = (h2 * 1315423911u ^ (uint32_t)t2 * 3266489917u) & 0xFFFFu;
    int32_t pos = g_llama.ngram3_ht[h3] - 1;
    if (pos >= 3 && pos + 1 < n - 1) {
        if (g_llama.ngram_hist[pos - 3] == g_llama.ngram_hist[n - 4] &&
            g_llama.ngram_hist[pos - 2] == t2 &&
            g_llama.ngram_hist[pos - 1] == t1 &&
            g_llama.ngram_hist[pos] == t0) {
            uint32_t copied = 0;
            while (copied < max_draft && pos + 1 + (int32_t)copied < n) {
                llama_token cand = g_llama.ngram_hist[pos + 1 + (int32_t)copied];
                if (anubis_llama_is_eos(cand)) break;
                out[copied++] = cand;
            }
            return copied;
        }
    }
    return 0;
}

static void record_recent_token(llama_token tok) {
    g_llama.recent_gen[g_llama.recent_gen_pos] = tok;
    g_llama.recent_gen_pos = (g_llama.recent_gen_pos + 1) % 128;
    if (g_llama.recent_gen_len < 128) g_llama.recent_gen_len++;
    ngram_record_token(tok);
}

static int32_t sample_logits_fast(float* logits, int32_t n, float temperature, float top_p, float repeat_penalty) {
    /* Pénalise chaque token unique AU PLUS UNE FOIS (les 64 derniers) et exclut les retours à la ligne \n */
    int win = g_llama.recent_gen_len < 64 ? g_llama.recent_gen_len : 64;
    llama_token seen[64];
    int seen_cnt = 0;
    for (int r = 0; r < win; ++r) {
        int idx = (g_llama.recent_gen_pos - 1 - r + 128) % 128;
        llama_token rt = g_llama.recent_gen[idx];
        if (rt < 0 || rt >= n || rt == g_llama.nl_token || rt == g_llama.nl2_token) {
            continue;
        }
        int dup = 0;
        for (int s = 0; s < seen_cnt; ++s) {
            if (seen[s] == rt) { dup = 1; break; }
        }
        if (dup) continue;
        seen[seen_cnt++] = rt;

        if (repeat_penalty > 1.0f) {
            if (logits[rt] > 0.0f) logits[rt] /= repeat_penalty;
            else logits[rt] *= repeat_penalty;
        } else {
            logits[rt] -= 0.35f;
        }
    }

    /* Application optionnelle de la grammaire GBNF du preset actif */
    if (g_llama.grammar_smpl && g_llama.sampler_apply && g_llama.g_tok_data) {
        for (int32_t i = 0; i < n; ++i) {
            g_llama.g_tok_data[i].id = i;
            g_llama.g_tok_data[i].logit = logits[i];
            g_llama.g_tok_data[i].p = 0.0f;
        }
        llama_token_data_array cur_p = { g_llama.g_tok_data, (size_t)n, -1, false };
        g_llama.sampler_apply(g_llama.grammar_smpl, &cur_p);
        for (size_t i = 0; i < cur_p.size; ++i) {
            logits[cur_p.data[i].id] = cur_p.data[i].logit;
        }
    }

    int32_t chosen = 0;
    double chosen_prob = 1.0;
    if (temperature <= 0.05f) {
        int32_t best = 0;
        float best_val = logits[0];
        for (int32_t i = 1; i < n; ++i) {
            if (logits[i] > best_val) {
                best_val = logits[i];
                best = i;
            }
        }
        chosen = best;
        chosen_prob = 0.85;
    } else {
        enum { K = 32 };
        int32_t top_idx[K];
        float   top_val[K];
        for (int j = 0; j < K; ++j) {
            top_idx[j] = 0;
            top_val[j] = -1e30f;
        }
        float min_top = -1e30f;
        int min_pos = 0;

        for (int32_t i = 0; i < n; ++i) {
            float v = logits[i];
            if (v > min_top) {
                top_val[min_pos] = v;
                top_idx[min_pos] = i;
                min_top = top_val[0];
                min_pos = 0;
                for (int j = 1; j < K; ++j) {
                    if (top_val[j] < min_top) {
                        min_top = top_val[j];
                        min_pos = j;
                    }
                }
            }
        }

        float max_l = top_val[0];
        for (int j = 1; j < K; ++j) {
            if (top_val[j] > max_l) max_l = top_val[j];
        }

        double probs[K];
        double sum = 0.0;
        for (int j = 0; j < K; ++j) {
            probs[j] = exp((double)(top_val[j] - max_l) / (double)temperature);
            sum += probs[j];
        }

        double eff_sum = sum;
        int eff_k = K;
        /* N'applique le tri Top-P que si top_p < 0.92 (évite O(K^2) inutile sinon) */
        if (top_p > 0.0f && top_p < 0.92f && sum > 0.0) {
            for (int a = 0; a < K - 1; ++a) {
                for (int b = a + 1; b < K; ++b) {
                    if (probs[b] > probs[a]) {
                        double tp = probs[a]; probs[a] = probs[b]; probs[b] = tp;
                        int32_t ti = top_idx[a]; top_idx[a] = top_idx[b]; top_idx[b] = ti;
                    }
                }
            }
            double cum = 0.0;
            for (int j = 0; j < K; ++j) {
                cum += probs[j] / sum;
                if (cum >= (double)top_p) {
                    eff_k = j + 1;
                    break;
                }
            }
            eff_sum = 0.0;
            for (int j = 0; j < eff_k; ++j) eff_sum += probs[j];
        }

        double r = ((double)(llama_rand(&g_llama.prng) & 0xFFFFFF) / (double)0x1000000) * eff_sum;
        double acc = 0.0;
        chosen = top_idx[0];
        chosen_prob = probs[0] / (sum > 0.0 ? sum : 1.0);
        for (int j = 0; j < eff_k; ++j) {
            acc += probs[j];
            if (acc >= r) {
                chosen = top_idx[j];
                chosen_prob = probs[j] / (sum > 0.0 ? sum : 1.0);
                break;
            }
        }
    }

    if (chosen_prob < 1e-6) chosen_prob = 1e-6;
    g_llama.sum_nll += -log(chosen_prob);
    g_llama.nll_count++;

    if (g_llama.grammar_smpl && g_llama.sampler_accept) {
        g_llama.sampler_accept(g_llama.grammar_smpl, chosen);
    }
    return chosen;
}

double anubis_llama_avg_nll(void) {
    if (g_llama.nll_count == 0) return 0.0;
    return g_llama.sum_nll / (double)g_llama.nll_count;
}

/* Exécute la tête MTP (blk.40) en < 1 ms pour prédire le prochain token draft */
static void run_mtp_draft(llama_token last_accepted_tok, int32_t batch_row_idx, llama_pos pos_for_mtp) {
    g_llama.has_mtp_draft = 0;
    if (!g_llama.mtp_active || g_llama.spec_disabled) return;

    float* h = g_llama.get_embeddings_nextn_ith(g_llama.ctx, batch_row_idx);
    if (!h) return;

    g_llama.batch_ext_clear(g_llama.mtp_batch);
    int32_t idx = g_llama.batch_ext_add_token(g_llama.mtp_batch, 0, last_accepted_tok);
    if (idx < 0) return;

    llama_pos p = pos_for_mtp;
    g_llama.batch_ext_set_pos(g_llama.mtp_batch, idx, &p);
    llama_embd emb = { h, 1, (size_t)g_llama.n_embd_nextn };
    if (!g_llama.batch_ext_set_embd_state(g_llama.mtp_batch, idx, emb)) {
        g_llama.mtp_active = 0;
        return;
    }
    g_llama.batch_ext_set_output_logits(g_llama.mtp_batch, idx, true);

    /* LLAMA_PROCESS_TYPE_DECODE = 1 */
    if (g_llama.process(g_llama.ctx_mtp, 1, g_llama.mtp_batch) != 0) {
        g_llama.mtp_active = 0;
        return;
    }

    float* d_logits = g_llama.get_logits_ith(g_llama.ctx_mtp, 0);
    if (!d_logits) return;
    llama_token draft = sample_logits_fast(d_logits, g_llama.n_vocab, 0.0f, 1.0f, 1.0f);
    if (!anubis_llama_is_eos(draft)) {
        g_llama.mtp_draft_tok = draft;
        g_llama.has_mtp_draft = 1;
    }
}

int anubis_llama_decode_step(int32_t input_token, float temperature, int32_t* out_token) {
    if (!g_llama.active || !out_token) return ANUBIS_ERR_NO_BACKEND;

    llama_token tok = input_token;
    llama_batch batch = g_llama.batch_get_one(&tok, 1);
    if (g_llama.decode(g_llama.ctx, batch) != 0) {
        return ANUBIS_ERR_OOM_VRAM;
    }
    g_llama.n_past += 1;

    float* logits = g_llama.get_logits_ith(g_llama.ctx, -1);
    if (!logits) return ANUBIS_ERR_IO;
    *out_token = sample_logits_fast(logits, g_llama.n_vocab, temperature, 0.9f, 1.05f);
    return ANUBIS_OK;
}

/* Décodage spéculatif IN-PROCESS (MTP blk.40 + ngram-mod fallback, Top-P + RepeatPenalty) */
int anubis_llama_decode_speculative(const int32_t* input_tokens, uint32_t count,
                                    float temperature, float top_p, float repeat_penalty,
                                    int32_t* out_tokens, uint32_t* out_accepted) {
    if (!g_llama.active || !input_tokens || count == 0 || !out_tokens || !out_accepted) {
        return ANUBIS_ERR_NO_BACKEND;
    }

    /* Construit le batch spéculatif in-process :
       - MTP blk.40 (soumis au cooldown adaptatif en cas de misses répétés)
       - 5-gram strict C (coût lookup ~100ns, toujours actif dès qu'un motif de 5 tokens se répète) */
    int32_t local_in[3];
    uint32_t local_cnt = 1;
    local_in[0] = input_tokens[0];
    if (g_llama.ngram_len == 0 || g_llama.ngram_hist[g_llama.ngram_len - 1] != local_in[0]) {
        ngram_record_token(local_in[0]);
    }

    if (g_llama.spec_cooldown > 0) {
        g_llama.spec_cooldown--;
        g_llama.has_mtp_draft = 0;
    }

    if (!g_llama.spec_disabled && g_llama.spec_batch_ready && g_llama.memory_seq_rm && g_llama.get_memory) {
        int32_t n = g_llama.ngram_len;
        llama_token p1 = (n >= 2) ? g_llama.ngram_hist[n - 2] : 0;
        llama_token p2 = (n >= 3) ? g_llama.ngram_hist[n - 3] : 0;

        if (g_llama.spec_cooldown == 0 && g_llama.has_mtp_draft) {
            local_in[1] = g_llama.mtp_draft_tok;
            local_cnt = 2;
            g_llama.has_mtp_draft = 0;
            int32_t ng_pos = g_llama.ngram3_ht[(((uint32_t)local_in[0] * 2654435761u ^ (uint32_t)local_in[1] * 2246822519u) * 1315423911u ^ (uint32_t)p1 * 3266489917u) & 0xFFFFu] - 1;
            if (ng_pos >= 3 && ng_pos + 1 < n &&
                g_llama.ngram_hist[ng_pos - 3] == p2 &&
                g_llama.ngram_hist[ng_pos - 2] == p1 &&
                g_llama.ngram_hist[ng_pos - 1] == local_in[0] &&
                g_llama.ngram_hist[ng_pos] == local_in[1] &&
                !anubis_llama_is_eos(g_llama.ngram_hist[ng_pos + 1])) {
                local_in[2] = g_llama.ngram_hist[ng_pos + 1];
                local_cnt = 3;
            } else if (count > 2 && input_tokens[1] == local_in[1]) {
                local_in[2] = input_tokens[2];
                local_cnt = 3;
            }
        } else {
            uint32_t ng = ngram_lookup_draft(p2, p1, local_in[0], &local_in[1], 2);
            if (ng > 0) {
                local_cnt += ng;
            } else if (count > 1) {
                uint32_t extra = count - 1;
                if (extra > 2) extra = 2;
                for (uint32_t i = 0; i < extra; ++i) local_in[1 + i] = input_tokens[1 + i];
                local_cnt += extra;
            }
        }
    }

    if (local_cnt == 1) {
        int rc = anubis_llama_decode_step(local_in[0], temperature, &out_tokens[0]);
        *out_accepted = (rc == ANUBIS_OK) ? 1 : 0;
        if (rc == ANUBIS_OK && !anubis_llama_is_eos(out_tokens[0])) {
            record_recent_token(out_tokens[0]);
            if (g_llama.spec_cooldown == 0) {
                run_mtp_draft(out_tokens[0], 0, g_llama.n_past);
            }
        }
        return rc;
    }

    llama_batch* b = &g_llama.spec_batch;
    b->n_tokens = (int32_t)local_cnt;
    for (uint32_t i = 0; i < local_cnt; ++i) {
        b->token[i] = local_in[i];
        b->pos[i] = g_llama.n_past + (llama_pos)i;
        b->n_seq_id[i] = 1;
        b->seq_id[i][0] = 0;
        b->logits[i] = 1;
    }

    if (g_llama.decode(g_llama.ctx, *b) != 0) {
        return ANUBIS_ERR_OOM_VRAM;
    }

    uint32_t accepted = 0;
    for (uint32_t i = 0; i < local_cnt; ++i) {
        float* logits = g_llama.get_logits_ith(g_llama.ctx, (int32_t)i);
        if (!logits) break;
        int32_t tok = sample_logits_fast(logits, g_llama.n_vocab, temperature, top_p, repeat_penalty);
        out_tokens[accepted++] = tok;
        record_recent_token(tok);
        if (anubis_llama_is_eos(tok)) {
            break;
        }
        if (i + 1 < local_cnt && tok != local_in[i + 1]) {
            break;
        }
    }

    if (accepted < local_cnt) {
        llama_memory_t mem = g_llama.get_memory(g_llama.ctx);
        bool ok = false;
        if (mem) {
            ok = g_llama.memory_seq_rm(mem, 0, g_llama.n_past + (llama_pos)accepted, -1);
        }
        if (!ok) {
            g_llama.n_past += (llama_pos)local_cnt;
            g_llama.spec_disabled = 1;
            g_llama.mtp_active = 0;
            *out_accepted = accepted;
            return ANUBIS_OK;
        }
    }

    if (accepted > 1) {
        g_llama.spec_miss_streak = 0;
        g_llama.spec_backoff = 4;
    } else {
        g_llama.spec_miss_streak++;
        if (g_llama.spec_miss_streak >= 4) {
            int cd = g_llama.spec_backoff > 0 ? g_llama.spec_backoff : 4;
            g_llama.spec_cooldown = cd;
            if (g_llama.spec_backoff < 8) {
                g_llama.spec_backoff = cd * 2;
            }
            g_llama.spec_miss_streak = 0;
            g_llama.has_mtp_draft = 0;
        }
    }

    /* Prédit immédiatement le prochain draft MTP depuis le hidden state de la dernière position acceptée */
    int32_t last_row = (int32_t)(accepted - 1);
    llama_pos next_pos = g_llama.n_past + (llama_pos)accepted;
    if (g_llama.spec_cooldown == 0 && accepted > 0 && !anubis_llama_is_eos(out_tokens[last_row])) {
        run_mtp_draft(out_tokens[last_row], last_row, next_pos);
    }

    g_llama.n_past = next_pos;
    *out_accepted = accepted;
    return ANUBIS_OK;
}

ANUBIS_API int anubis_llama_sillage_stats(uint64_t* out_decode_calls, uint64_t* out_kv_blocks, uint64_t* out_moe_touches) {
    if (!g_llama.active || !g_llama.sillage_get_stats) return 0;
    return g_llama.sillage_get_stats(out_decode_calls, out_kv_blocks, out_moe_touches);
}

int anubis_llama_state_save(const char* path) {
    if (!g_llama.active || !path || !g_llama.state_get_size || !g_llama.state_get_data) {
        return ANUBIS_ERR_NO_BACKEND;
    }
    size_t sz = g_llama.state_get_size(g_llama.ctx);
    if (sz == 0) return ANUBIS_ERR_IO;
    uint8_t* buf = (uint8_t*)malloc(sz);
    if (!buf) return ANUBIS_ERR_OOM_RAM;
    size_t got = g_llama.state_get_data(g_llama.ctx, buf, sz);
    FILE* f = fopen(path, "wb");
    if (!f) {
        free(buf);
        return ANUBIS_ERR_IO;
    }
    fwrite(buf, 1, got, f);
    fclose(f);
    free(buf);
    return ANUBIS_OK;
}

int anubis_llama_state_load(const char* path) {
    if (!g_llama.active || !path || !g_llama.state_set_data) {
        return ANUBIS_ERR_NO_BACKEND;
    }
    FILE* f = fopen(path, "rb");
    if (!f) return ANUBIS_ERR_IO;
    fseek(f, 0, SEEK_END);
    long sz = ftell(f);
    fseek(f, 0, SEEK_SET);
    if (sz <= 0) {
        fclose(f);
        return ANUBIS_ERR_IO;
    }
    uint8_t* buf = (uint8_t*)malloc((size_t)sz);
    if (!buf) {
        fclose(f);
        return ANUBIS_ERR_OOM_RAM;
    }
    size_t rd = fread(buf, 1, (size_t)sz, f);
    fclose(f);
    size_t used = g_llama.state_set_data(g_llama.ctx, buf, rd);
    free(buf);
    return used > 0 ? ANUBIS_OK : ANUBIS_ERR_IO;
}

int anubis_llama_get_frame_view(TrameFrameView* out_frame) {
    if (!out_frame) return ANUBIS_ERR_INVALID_ARG;
    memset(out_frame, 0, sizeof(*out_frame));
    if (!g_llama.active || !g_llama.ctx || !g_llama.vocab || !g_llama.get_logits_ith || !g_llama.vocab_n_tokens) {
        return ANUBIS_ERR_NO_BACKEND;
    }
    if (g_llama.mire_get_hidden_ith) {
        out_frame->hidden_state = g_llama.mire_get_hidden_ith(g_llama.ctx, -1, &out_frame->d_model);
    }
    float* logits = g_llama.get_logits_ith(g_llama.ctx, -1);
    if (!logits && !out_frame->hidden_state) {
        return ANUBIS_ERR_NO_BACKEND;
    }
    out_frame->logits       = logits;
    out_frame->vocab_size   = (uint32_t)g_llama.vocab_n_tokens(g_llama.vocab);
    out_frame->kv_epoch     = trame_kv_epoch_load();
    out_frame->kv_epoch_ptr = trame_kv_epoch_ptr();
    return ANUBIS_OK;
}

int anubis_llama_mire_score_tokens(const int32_t* token_ids, uint32_t n_tokens, float* out_scores) {
    if (!g_llama.active || !g_llama.ctx || !g_llama.mire_score_tokens || !token_ids || n_tokens == 0 || !out_scores) {
        return ANUBIS_ERR_NO_BACKEND;
    }
    return g_llama.mire_score_tokens(g_llama.ctx, -1, token_ids, n_tokens, out_scores);
}
