#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#include <stdint.h>
#include <stddef.h>
#include <stdbool.h>

typedef int32_t llama_token;
typedef int32_t llama_pos;
typedef int32_t llama_seq_id;

typedef struct llama_context llama_context;
typedef struct llama_batch_ext llama_batch_ext;

typedef struct {
    int32_t        n_tokens;
    llama_token*   token;
    float*         embd;
    llama_pos*     pos;
    int32_t*       n_seq_id;
    llama_seq_id** seq_id;
    int8_t*        logits;
} llama_batch;

typedef void    (*pfn_llama_backend_init)(void);
typedef void    (*pfn_llama_backend_free)(void);
typedef int32_t (*pfn_llama_decode)(llama_context* ctx, llama_batch batch);
typedef int32_t (*pfn_llama_process)(llama_context* ctx, int32_t type, llama_batch_ext* batch);

typedef void* (*pfn_sillage_runtime_init)(size_t arena_bytes);
typedef void  (*pfn_sillage_runtime_destroy)(void* ctx);
typedef void  (*pfn_sillage_runtime_on_decode)(void* ctx, uint32_t n_tokens, uint32_t n_past);
typedef void  (*pfn_sillage_runtime_on_kv_store)(void* ctx, uint32_t layer_id, uint32_t block_idx, const void* msb_ptr, uint32_t msb_len, const void* lsb_ptr, uint32_t lsb_len);
typedef void  (*pfn_sillage_runtime_stats)(void* ctx, uint64_t* out_decode_calls, uint64_t* out_kv_blocks, uint64_t* out_moe_touches);

static HMODULE g_unsloth = NULL;
static HMODULE g_sillage = NULL;
static void*   g_sillage_ctx = NULL;

static pfn_llama_backend_init g_fn_backend_init = NULL;
static pfn_llama_backend_free g_fn_backend_free = NULL;
static pfn_llama_decode       g_fn_decode       = NULL;
static pfn_llama_process      g_fn_process      = NULL;

static pfn_sillage_runtime_init        g_sil_init     = NULL;
static pfn_sillage_runtime_destroy     g_sil_destroy  = NULL;
static pfn_sillage_runtime_on_decode   g_sil_decode   = NULL;
static pfn_sillage_runtime_on_kv_store g_sil_kv_store = NULL;
static pfn_sillage_runtime_stats       g_sil_stats    = NULL;
static uint32_t                        g_kv_tokens    = 0;
static uint32_t                        g_last_kv_blk  = UINT32_MAX;

static void ensure_loaded(void) {
    if (g_unsloth) return;
    g_unsloth = LoadLibraryA("llama_unsloth.dll");
    if (g_unsloth) {
        g_fn_backend_init = (pfn_llama_backend_init)GetProcAddress(g_unsloth, "llama_backend_init");
        g_fn_backend_free = (pfn_llama_backend_free)GetProcAddress(g_unsloth, "llama_backend_free");
        g_fn_decode       = (pfn_llama_decode)GetProcAddress(g_unsloth, "llama_decode");
        g_fn_process      = (pfn_llama_process)GetProcAddress(g_unsloth, "llama_process");
    }
    g_sillage = LoadLibraryA("sillage.dll");
    if (g_sillage) {
        g_sil_init     = (pfn_sillage_runtime_init)GetProcAddress(g_sillage, "sillage_runtime_init");
        g_sil_destroy  = (pfn_sillage_runtime_destroy)GetProcAddress(g_sillage, "sillage_runtime_destroy");
        g_sil_decode   = (pfn_sillage_runtime_on_decode)GetProcAddress(g_sillage, "sillage_runtime_on_decode");
        g_sil_kv_store = (pfn_sillage_runtime_on_kv_store)GetProcAddress(g_sillage, "sillage_runtime_on_kv_store");
        g_sil_stats    = (pfn_sillage_runtime_stats)GetProcAddress(g_sillage, "sillage_runtime_stats");
        if (g_sil_init && !g_sillage_ctx) {
            g_sillage_ctx = g_sil_init(64u * 1024u * 1024u);
        }
    }
}

__declspec(dllexport) void llama_backend_init(void) {
    ensure_loaded();
    if (g_fn_backend_init) g_fn_backend_init();
}

__declspec(dllexport) void llama_backend_free(void) {
    if (g_sillage_ctx && g_sil_destroy) {
        g_sil_destroy(g_sillage_ctx);
        g_sillage_ctx = NULL;
    }
    if (g_fn_backend_free) g_fn_backend_free();
}

__declspec(dllexport) int32_t llama_decode(llama_context* ctx, llama_batch batch) {
    if (!g_unsloth) ensure_loaded();
    uint32_t nt = (uint32_t)(batch.n_tokens > 0 ? batch.n_tokens : 1);
    if (g_sillage_ctx && g_sil_decode) {
        g_sil_decode(g_sillage_ctx, nt, g_kv_tokens);
        g_kv_tokens += nt;
        uint32_t blk = g_kv_tokens >> 6;
        if (blk != g_last_kv_blk && g_sil_kv_store) {
            g_last_kv_blk = blk;
            g_sil_kv_store(g_sillage_ctx, 0, blk, NULL, 0, NULL, 0);
        }
    }
    return g_fn_decode ? g_fn_decode(ctx, batch) : -1;
}

__declspec(dllexport) int32_t llama_process(llama_context* ctx, int32_t type, llama_batch_ext* batch) {
    if (!g_unsloth) ensure_loaded();
    if (g_sillage_ctx && g_sil_decode) {
        g_sil_decode(g_sillage_ctx, 1, 0);
    }
    return g_fn_process ? g_fn_process(ctx, type, batch) : -1;
}

__declspec(dllexport) int llama_sillage_get_stats(uint64_t* out_decode_calls, uint64_t* out_kv_blocks, uint64_t* out_moe_touches) {
    if (!g_sillage_ctx || !g_sil_stats) return 0;
    g_sil_stats(g_sillage_ctx, out_decode_calls, out_kv_blocks, out_moe_touches);
    return 1;
}
