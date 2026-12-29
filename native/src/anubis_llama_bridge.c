/*
 * Anubis llama.cpp Dynamic Bridge (llama.dll — ABI exacte b13800)
 * Charge dynamiquement llama.dll (et ggml-cuda.dll / ggml-cpu-*.dll) au runtime
 * pour exécuter de vrais fichiers .gguf (ex. Qwen4-35B-A3B-Q5PLE) derrière l'ABI plate Anubis.
 */

#include "../include/anubis_types.h"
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

typedef struct llama_model   llama_model;
typedef struct llama_context llama_context;
typedef struct llama_vocab   llama_vocab;
typedef struct llama_memory_i* llama_memory_t;
typedef int32_t              llama_token;
typedef int32_t              llama_pos;
typedef int32_t              llama_seq_id;

typedef struct {
    int32_t      n_tokens;
    llama_token* token;
    float*       embd;
    llama_pos*   pos;
    int32_t*     n_seq_id;
    llama_seq_id** seq_id;
    int8_t*      logits;
} llama_batch;

/* Layout binaire EXACT de struct llama_model_params (llama.cpp b13800, include/llama.h:332-370) */
typedef struct {
    void*        devices;
    const void*  tensor_buft_overrides;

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

/* Layout binaire EXACT de struct llama_context_params (llama.cpp b13800, include/llama.h:379-453) */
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
typedef int32_t              (*pfn_llama_tokenize)(const llama_vocab* vocab, const char* text, int32_t text_len,
                                                   llama_token* tokens, int32_t n_tokens_max, bool add_special, bool parse_special);
typedef int32_t              (*pfn_llama_token_to_piece)(const llama_vocab* vocab, llama_token token,
                                                         char* buf, int32_t length, int32_t lstrip, bool special);
typedef llama_batch          (*pfn_llama_batch_get_one)(llama_token* tokens, int32_t n_tokens);
typedef int32_t              (*pfn_llama_decode)(llama_context* ctx, llama_batch batch);
typedef float*               (*pfn_llama_get_logits_ith)(llama_context* ctx, int32_t i);
typedef size_t               (*pfn_llama_state_get_size)(llama_context* ctx);
typedef size_t               (*pfn_llama_state_get_data)(llama_context* ctx, uint8_t* dst, size_t size);
typedef size_t               (*pfn_llama_state_set_data)(llama_context* ctx, const uint8_t* src, size_t size);
typedef llama_memory_t       (*pfn_llama_get_memory)(const llama_context* ctx);
typedef void                 (*pfn_llama_memory_clear)(llama_memory_t mem, bool data);

typedef struct {
#ifdef _WIN32
    HMODULE lib;
#endif
    int active;
    llama_model* model;
    llama_context* ctx;
    const llama_vocab* vocab;
    int32_t n_vocab;
    llama_token eos_token;
    uint32_t prng;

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
    pfn_llama_tokenize tokenize;
    pfn_llama_token_to_piece token_to_piece;
    pfn_llama_batch_get_one batch_get_one;
    pfn_llama_decode decode;
    pfn_llama_get_logits_ith get_logits_ith;
    pfn_llama_state_get_size state_get_size;
    pfn_llama_state_get_data state_get_data;
    pfn_llama_state_set_data state_set_data;
    pfn_llama_get_memory get_memory;
    pfn_llama_memory_clear memory_clear;
} LlamaBridge;

static LlamaBridge g_llama = {0};

int anubis_llama_is_active(void) {
    return g_llama.active;
}

void anubis_llama_unload(void) {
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

int anubis_llama_load(const char* model_path, const char* llama_dll_path,
                      int32_t n_gpu_layers, uint32_t n_ctx, uint32_t n_threads) {
#ifndef _WIN32
    (void)model_path; (void)llama_dll_path; (void)n_gpu_layers; (void)n_ctx; (void)n_threads;
    return ANUBIS_ERR_NO_BACKEND;
#else
    if (!model_path || model_path[0] == '\0') return ANUBIS_ERR_INVALID_ARG;
    anubis_llama_unload();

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
    g_llama.tokenize             = (pfn_llama_tokenize)GetProcAddress(h, "llama_tokenize");
    g_llama.token_to_piece       = (pfn_llama_token_to_piece)GetProcAddress(h, "llama_token_to_piece");
    g_llama.batch_get_one        = (pfn_llama_batch_get_one)GetProcAddress(h, "llama_batch_get_one");
    g_llama.decode               = (pfn_llama_decode)GetProcAddress(h, "llama_decode");
    g_llama.get_logits_ith       = (pfn_llama_get_logits_ith)GetProcAddress(h, "llama_get_logits_ith");
    g_llama.state_get_size       = (pfn_llama_state_get_size)GetProcAddress(h, "llama_state_get_size");
    g_llama.state_get_data       = (pfn_llama_state_get_data)GetProcAddress(h, "llama_state_get_data");
    g_llama.state_set_data       = (pfn_llama_state_set_data)GetProcAddress(h, "llama_state_set_data");
    g_llama.get_memory           = (pfn_llama_get_memory)GetProcAddress(h, "llama_get_memory");
    g_llama.memory_clear         = (pfn_llama_memory_clear)GetProcAddress(h, "llama_memory_clear");

    if (!g_llama.backend_init || !g_llama.model_default_params || !g_llama.ctx_default_params ||
        !g_llama.model_load || !g_llama.init_from_model || !g_llama.get_vocab ||
        !g_llama.tokenize || !g_llama.token_to_piece || !g_llama.batch_get_one ||
        !g_llama.decode || !g_llama.get_logits_ith) {
        anubis_llama_unload();
        return ANUBIS_ERR_NO_BACKEND;
    }

    g_llama.backend_init();

    llama_model_params mparams = g_llama.model_default_params();
    mparams.n_gpu_layers = n_gpu_layers;

    g_llama.model = g_llama.model_load(model_path, mparams);
    if (!g_llama.model) {
        anubis_llama_unload();
        return ANUBIS_ERR_IO;
    }

    llama_context_params cparams = g_llama.ctx_default_params();
    cparams.n_ctx = n_ctx > 0 ? n_ctx : 4096;
    cparams.n_batch = 512;
    cparams.n_ubatch = 512;
    cparams.n_threads = n_threads > 0 ? (int32_t)n_threads : 8;
    cparams.n_threads_batch = cparams.n_threads;
    cparams.flash_attn_type = 1; /* LLAMA_FLASH_ATTN_TYPE_ENABLED */
    cparams.type_k = 8;          /* GGML_TYPE_Q8_0 : divise par 2 la VRAM du KV cache */
    cparams.type_v = 8;          /* GGML_TYPE_Q8_0 */
    cparams.offload_kqv = true;
    cparams.op_offload = true;

    g_llama.ctx = g_llama.init_from_model(g_llama.model, cparams);
    if (!g_llama.ctx) {
        anubis_llama_unload();
        return ANUBIS_ERR_OOM_VRAM;
    }

    g_llama.vocab = g_llama.get_vocab(g_llama.model);
    g_llama.n_vocab = g_llama.vocab_n_tokens ? g_llama.vocab_n_tokens(g_llama.vocab) : 32000;
    g_llama.eos_token = g_llama.vocab_eos ? g_llama.vocab_eos(g_llama.vocab) : 2;
    g_llama.prng = 0x51A7BEEFu;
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
    }
    return ANUBIS_OK;
}

int anubis_llama_prefill(const int32_t* tokens, uint32_t count) {
    if (!g_llama.active || !tokens || count == 0) return ANUBIS_ERR_NO_BACKEND;
    llama_batch batch = g_llama.batch_get_one((llama_token*)tokens, (int32_t)count);
    if (g_llama.decode(g_llama.ctx, batch) != 0) {
        return ANUBIS_ERR_OOM_VRAM;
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

int anubis_llama_decode_step(int32_t input_token, float temperature, int32_t* out_token) {
    if (!g_llama.active || !out_token) return ANUBIS_ERR_NO_BACKEND;

    llama_token tok = input_token;
    llama_batch batch = g_llama.batch_get_one(&tok, 1);
    if (g_llama.decode(g_llama.ctx, batch) != 0) {
        return ANUBIS_ERR_OOM_VRAM;
    }

    float* logits = g_llama.get_logits_ith(g_llama.ctx, -1);
    if (!logits) return ANUBIS_ERR_IO;

    int32_t n = g_llama.n_vocab;
    if (temperature <= 0.05f) {
        int32_t best = 0;
        float best_val = logits[0];
        for (int32_t i = 1; i < n; ++i) {
            if (logits[i] > best_val) {
                best_val = logits[i];
                best = i;
            }
        }
        *out_token = best;
        return ANUBIS_OK;
    }

    float max_l = logits[0];
    for (int32_t i = 1; i < n; ++i) {
        if (logits[i] > max_l) max_l = logits[i];
    }

    double sum = 0.0;
    for (int32_t i = 0; i < n; ++i) {
        float scaled = (logits[i] - max_l) / temperature;
        if (scaled > -20.0f) sum += exp((double)scaled);
    }

    double r = ((double)(llama_rand(&g_llama.prng) & 0xFFFFFF) / (double)0x1000000) * sum;
    double acc = 0.0;
    int32_t chosen = 0;
    for (int32_t i = 0; i < n; ++i) {
        float scaled = (logits[i] - max_l) / temperature;
        if (scaled > -20.0f) {
            acc += exp((double)scaled);
            if (acc >= r) {
                chosen = i;
                break;
            }
        }
    }
    *out_token = chosen;
    return ANUBIS_OK;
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
