#include "sillage_bridge.h"
#include <stdlib.h>
#include <string.h>
#include <xmmintrin.h>

#define SILLAGE_MAX_KV_SLOTS  4096
#define SILLAGE_MAX_MOE_SLOTS 4096

typedef struct {
    uint32_t    layer_id;
    uint32_t    token_block_idx;
    const void* msb_ptr;
    uint32_t    msb_len_bytes;
    const void* lsb_ptr;
    uint32_t    lsb_len_bytes;
    uint8_t     mode;
    uint8_t     used;
} sillage_kv_slot_t;

typedef struct {
    uint64_t    mask;
    const void* payload_ptr;
    uint32_t    len_bytes;
    uint32_t    layer_id;
    uint32_t    expert_id;
    uint8_t     mode;
    uint8_t     is_cold;
    uint8_t     used;
    uint32_t    pin_count;
    uint32_t    hit_count;
} sillage_moe_slot_t;

typedef struct {
    uint32_t target_expert;
    uint32_t hits;
} sillage_markov_edge_t;

#define SILLAGE_MARKOV_SLOTS 1024

struct sillage_ctx {
    uint8_t*           base;
    size_t             capacity;
    int                owns_base;
    sillage_kv_slot_t  kv[SILLAGE_MAX_KV_SLOTS];
    uint32_t           kv_count;
    sillage_moe_slot_t moe[SILLAGE_MAX_MOE_SLOTS];
    uint32_t           moe_count;
    uint64_t           decode_calls;
    uint64_t           moe_touches;
    uint64_t           bytes_prefetched;
    uint32_t           last_layer_id;
    uint32_t           last_expert_id;
    sillage_markov_edge_t markov[SILLAGE_MARKOV_SLOTS][2];
};

static inline int is_aligned64(const void* p) {
    return p != NULL && (((uintptr_t)p) & 63u) == 0;
}

static inline uint32_t kv_hash(uint32_t layer_id, uint32_t blk) {
    uint32_t h = layer_id * 2654435761u ^ blk * 2246822519u;
    return h & (SILLAGE_MAX_KV_SLOTS - 1);
}

static inline uint32_t moe_hash(uint32_t layer_id, uint32_t exp_id) {
    uint32_t h = layer_id * 2654435761u ^ exp_id * 3266489917u;
    return h & (SILLAGE_MAX_MOE_SLOTS - 1);
}

SILLAGE_API sillage_ctx_t* sillage_init(void* base_ptr, size_t capacity_bytes) {
    if (!is_aligned64(base_ptr) || capacity_bytes < 64) {
        return NULL;
    }
    sillage_ctx_t* ctx = (sillage_ctx_t*)calloc(1, sizeof(sillage_ctx_t));
    if (!ctx) return NULL;
    ctx->base = (uint8_t*)base_ptr;
    ctx->capacity = capacity_bytes;
    return ctx;
}

SILLAGE_API void sillage_destroy(sillage_ctx_t* ctx) {
    free(ctx);
}

SILLAGE_API sillage_status_t sillage_kv_register_block(
    sillage_ctx_t* ctx,
    uint32_t       layer_id,
    uint32_t       token_block_idx,
    const void*    msb_ptr,
    uint32_t       msb_len_bytes,
    const void*    lsb_ptr,
    uint32_t       lsb_len_bytes,
    uint8_t        mode
) {
    if (!ctx) return SILLAGE_ERR_INVALID;
    if (msb_ptr && !is_aligned64(msb_ptr)) return SILLAGE_ERR_ALIGN;
    if (lsb_ptr && !is_aligned64(lsb_ptr)) return SILLAGE_ERR_ALIGN;

    uint32_t idx = kv_hash(layer_id, token_block_idx);
    for (uint32_t probe = 0; probe < SILLAGE_MAX_KV_SLOTS; ++probe) {
        uint32_t slot = (idx + probe) & (SILLAGE_MAX_KV_SLOTS - 1);
        sillage_kv_slot_t* s = &ctx->kv[slot];
        if (!s->used || (s->layer_id == layer_id && s->token_block_idx == token_block_idx)) {
            if (!s->used) ctx->kv_count++;
            s->layer_id = layer_id;
            s->token_block_idx = token_block_idx;
            s->msb_ptr = msb_ptr;
            s->msb_len_bytes = msb_len_bytes;
            s->lsb_ptr = lsb_ptr;
            s->lsb_len_bytes = lsb_len_bytes;
            s->mode = mode;
            s->used = 1;
            return SILLAGE_OK;
        }
    }
    return SILLAGE_ERR_OOM;
}

SILLAGE_API sillage_status_t sillage_kv_acquire_msb(
    sillage_ctx_t*  ctx,
    uint32_t        layer_id,
    uint32_t        token_block_idx,
    sillage_span_t* out_msb_span
) {
    if (!ctx || !out_msb_span) return SILLAGE_ERR_INVALID;
    uint32_t idx = kv_hash(layer_id, token_block_idx);
    for (uint32_t probe = 0; probe < SILLAGE_MAX_KV_SLOTS; ++probe) {
        uint32_t slot = (idx + probe) & (SILLAGE_MAX_KV_SLOTS - 1);
        const sillage_kv_slot_t* s = &ctx->kv[slot];
        if (!s->used) break;
        if (s->layer_id == layer_id && s->token_block_idx == token_block_idx) {
            if (s->mode == SILLAGE_MODE_EMPTY || !s->msb_ptr || s->msb_len_bytes == 0) {
                out_msb_span->ptr = NULL;
                out_msb_span->len_bytes = 0;
                out_msb_span->stride = 0;
                out_msb_span->mode = SILLAGE_MODE_EMPTY;
                out_msb_span->precision = 0;
                return SILLAGE_ERR_EMPTY;
            }
            out_msb_span->ptr = s->msb_ptr;
            out_msb_span->len_bytes = s->msb_len_bytes;
            out_msb_span->stride = 0;
            out_msb_span->mode = s->mode;
            out_msb_span->precision = 0;
            return SILLAGE_OK;
        }
    }
    return SILLAGE_ERR_INVALID;
}

SILLAGE_API sillage_status_t sillage_kv_refine_lsb(
    sillage_ctx_t* ctx,
    uint32_t       layer_id,
    uint32_t       token_block_idx,
    uint64_t       attention_mask,
    void*          dst_l1_aligned64
) {
    if (!ctx || !dst_l1_aligned64) return SILLAGE_ERR_INVALID;
    if (!is_aligned64(dst_l1_aligned64)) return SILLAGE_ERR_ALIGN;
    if (attention_mask == 0) return SILLAGE_ERR_EMPTY;

    uint32_t idx = kv_hash(layer_id, token_block_idx);
    for (uint32_t probe = 0; probe < SILLAGE_MAX_KV_SLOTS; ++probe) {
        uint32_t slot = (idx + probe) & (SILLAGE_MAX_KV_SLOTS - 1);
        const sillage_kv_slot_t* s = &ctx->kv[slot];
        if (!s->used) break;
        if (s->layer_id == layer_id && s->token_block_idx == token_block_idx) {
            if (!s->lsb_ptr || s->lsb_len_bytes == 0) return SILLAGE_ERR_EMPTY;
            /* Dépliage sélectif des sous-blocs actifs (64 bits = 64 sous-blocs de taille égale) */
            const uint32_t lane_bytes = s->lsb_len_bytes >> 6;
            const uint8_t* src = (const uint8_t*)s->lsb_ptr;
            uint8_t* dst = (uint8_t*)dst_l1_aligned64;
            if (lane_bytes == 0) {
                memcpy(dst, src, s->lsb_len_bytes);
                return SILLAGE_OK;
            }
            uint64_t m = attention_mask;
            while (m) {
                uint32_t bit = (uint32_t)__builtin_ctzll(m);
                memcpy(dst + (size_t)bit * lane_bytes, src + (size_t)bit * lane_bytes, lane_bytes);
                m &= (m - 1);
            }
            return SILLAGE_OK;
        }
    }
    return SILLAGE_ERR_INVALID;
}

SILLAGE_API sillage_status_t sillage_moe_register_expert(
    sillage_ctx_t* ctx,
    uint32_t       layer_id,
    uint32_t       expert_id,
    uint64_t       mask,
    const void*    payload_ptr,
    uint32_t       len_bytes,
    uint8_t        mode,
    uint8_t        is_cold
) {
    if (!ctx) return SILLAGE_ERR_INVALID;
    if (payload_ptr && !is_aligned64(payload_ptr)) return SILLAGE_ERR_ALIGN;

    uint32_t idx = moe_hash(layer_id, expert_id);
    for (uint32_t probe = 0; probe < SILLAGE_MAX_MOE_SLOTS; ++probe) {
        uint32_t slot = (idx + probe) & (SILLAGE_MAX_MOE_SLOTS - 1);
        sillage_moe_slot_t* s = &ctx->moe[slot];
        if (!s->used || (s->layer_id == layer_id && s->expert_id == expert_id)) {
            if (!s->used) ctx->moe_count++;
            s->layer_id = layer_id;
            s->expert_id = expert_id;
            s->mask = mask;
            s->payload_ptr = payload_ptr;
            s->len_bytes = len_bytes;
            s->mode = mode;
            s->is_cold = is_cold;
            s->used = 1;
            return SILLAGE_OK;
        }
    }
    return SILLAGE_ERR_OOM;
}

SILLAGE_API sillage_status_t sillage_moe_get_expert_view(
    sillage_ctx_t*         ctx,
    uint32_t               layer_id,
    uint32_t               expert_id,
    sillage_expert_view_t* out_view
) {
    if (!ctx || !out_view) return SILLAGE_ERR_INVALID;
    uint32_t idx = moe_hash(layer_id, expert_id);
    for (uint32_t probe = 0; probe < SILLAGE_MAX_MOE_SLOTS; ++probe) {
        uint32_t slot = (idx + probe) & (SILLAGE_MAX_MOE_SLOTS - 1);
        sillage_moe_slot_t* s = &ctx->moe[slot];
        if (!s->used) break;
        if (s->layer_id == layer_id && s->expert_id == expert_id) {
            s->pin_count++;
            out_view->mask = s->mask;
            out_view->expert_id = s->expert_id;
            out_view->layer_id = s->layer_id;
            out_view->is_cold = s->is_cold;
            memset(out_view->reserved, 0, sizeof(out_view->reserved));
            out_view->payload.ptr = s->payload_ptr;
            out_view->payload.len_bytes = s->len_bytes;
            out_view->payload.stride = 0;
            out_view->payload.mode = s->mode;
            out_view->payload.precision = 1;
            return (s->mode == SILLAGE_MODE_EMPTY || s->mask == 0) ? SILLAGE_ERR_EMPTY : SILLAGE_OK;
        }
    }
    return SILLAGE_ERR_INVALID;
}

SILLAGE_API void sillage_moe_release_expert(
    sillage_ctx_t* ctx,
    uint32_t       layer_id,
    uint32_t       expert_id
) {
    if (!ctx) return;
    uint32_t idx = moe_hash(layer_id, expert_id);
    for (uint32_t probe = 0; probe < SILLAGE_MAX_MOE_SLOTS; ++probe) {
        uint32_t slot = (idx + probe) & (SILLAGE_MAX_MOE_SLOTS - 1);
        sillage_moe_slot_t* s = &ctx->moe[slot];
        if (!s->used) break;
        if (s->layer_id == layer_id && s->expert_id == expert_id) {
            if (s->pin_count > 0) s->pin_count--;
            return;
        }
    }
}

SILLAGE_API sillage_ctx_t* sillage_runtime_init(size_t arena_bytes) {
    if (arena_bytes < 4096) arena_bytes = 4096;
#ifdef _WIN32
    void* base = _aligned_malloc(arena_bytes, 64);
#else
    void* base = aligned_alloc(64, (arena_bytes + 63) & ~(size_t)63);
#endif
    if (!base) return NULL;
    sillage_ctx_t* ctx = sillage_init(base, arena_bytes);
    if (!ctx) {
#ifdef _WIN32
        _aligned_free(base);
#else
        free(base);
#endif
        return NULL;
    }
    ctx->owns_base = 1;
    return ctx;
}

SILLAGE_API void sillage_runtime_destroy(sillage_ctx_t* ctx) {
    if (!ctx) return;
    void* base = ctx->owns_base ? ctx->base : NULL;
    free(ctx);
    if (base) {
#ifdef _WIN32
        _aligned_free(base);
#else
        free(base);
#endif
    }
}

SILLAGE_API void sillage_runtime_on_decode(sillage_ctx_t* ctx, uint32_t n_tokens, uint32_t n_past) {
    (void)n_tokens;
    (void)n_past;
    if (!ctx) return;
    ctx->decode_calls++;
}

SILLAGE_API void sillage_runtime_on_kv_store(sillage_ctx_t* ctx, uint32_t layer_id, uint32_t block_idx, const void* msb_ptr, uint32_t msb_len, const void* lsb_ptr, uint32_t lsb_len) {
    if (!ctx) return;
    (void)sillage_kv_register_block(ctx, layer_id, block_idx, msb_ptr, msb_len, lsb_ptr, lsb_len, SILLAGE_MODE_SPARSE);
}

SILLAGE_API void sillage_runtime_on_moe_touch(sillage_ctx_t* ctx, uint32_t layer_id, uint32_t expert_id, const void* payload_ptr, uint32_t len_bytes) {
    if (!ctx) return;
    ctx->moe_touches++;

    uint32_t idx = moe_hash(layer_id, expert_id);
    uint32_t hits = 1;
    uint32_t target_slot = idx;
    /* Probe borné O(1) (max 4 slots) avec éviction du slot le moins chaud si collision */
    for (uint32_t probe = 0; probe < 4; ++probe) {
        uint32_t slot = (idx + probe) & (SILLAGE_MAX_MOE_SLOTS - 1);
        sillage_moe_slot_t* s = &ctx->moe[slot];
        if (!s->used || (s->layer_id == layer_id && s->expert_id == expert_id)) {
            target_slot = slot;
            break;
        }
        if (s->hit_count < ctx->moe[target_slot].hit_count) {
            target_slot = slot;
        }
    }
    {
        sillage_moe_slot_t* s = &ctx->moe[target_slot];
        int is_new = (!s->used || s->layer_id != layer_id || s->expert_id != expert_id);
        if (is_new) {
            if (!s->used) ctx->moe_count++;
            s->hit_count = 1;
        } else {
            s->hit_count++;
        }
        hits = s->hit_count;
        s->layer_id = layer_id;
        s->expert_id = expert_id;
        s->mask = 0xFFFFFFFFFFFFFFFFULL;
        s->payload_ptr = payload_ptr;
        s->len_bytes = len_bytes;
        s->mode = SILLAGE_MODE_RAW;
        s->is_cold = (hits < 3) ? 1 : 0;
        s->used = 1;
    }

    /* Préchargement léger de la tête de tranche (512o) pour amorcer la TLB/ligne de cache */
    if (payload_ptr && len_bytes > 0) {
        const char* p = (const char*)payload_ptr;
        uint32_t budget = len_bytes < 512u ? len_bytes : 512u;
        for (uint32_t off = 0; off < budget; off += 64u) {
            _mm_prefetch(p + off, _MM_HINT_T0);
        }
        ctx->bytes_prefetched += budget;
    }

    /* Mise à jour de la table de transition Markov inter-couches (O(1)) */
    if (ctx->last_layer_id != layer_id) {
        uint32_t mk = ((ctx->last_layer_id * 2654435761u) ^ ctx->last_expert_id) & (SILLAGE_MARKOV_SLOTS - 1);
        sillage_markov_edge_t* e = ctx->markov[mk];
        if (e[0].target_expert == expert_id) {
            e[0].hits++;
        } else if (e[1].target_expert == expert_id) {
            e[1].hits++;
            if (e[1].hits > e[0].hits) {
                sillage_markov_edge_t tmp = e[0]; e[0] = e[1]; e[1] = tmp;
            }
        } else if (e[0].hits == 0) {
            e[0].target_expert = expert_id;
            e[0].hits = 1;
        } else {
            e[1].target_expert = expert_id;
            e[1].hits = 1;
        }
    }
    ctx->last_layer_id = layer_id;
    ctx->last_expert_id = expert_id;
}

SILLAGE_API uint32_t sillage_runtime_predict_next_expert(sillage_ctx_t* ctx, uint32_t layer_id, uint32_t cur_expert_id, uint32_t* out_top2) {
    if (!ctx || !out_top2) return 0;
    uint32_t mk = ((layer_id * 2654435761u) ^ cur_expert_id) & (SILLAGE_MARKOV_SLOTS - 1);
    const sillage_markov_edge_t* e = ctx->markov[mk];
    uint32_t cnt = 0;
    if (e[0].hits > 0) out_top2[cnt++] = e[0].target_expert;
    if (e[1].hits > 0) out_top2[cnt++] = e[1].target_expert;
    return cnt;
}

SILLAGE_API void sillage_runtime_stats(sillage_ctx_t* ctx, uint64_t* out_decode_calls, uint64_t* out_kv_blocks, uint64_t* out_moe_touches) {
    if (!ctx) return;
    if (out_decode_calls) *out_decode_calls = ctx->decode_calls;
    if (out_kv_blocks)    *out_kv_blocks    = ctx->kv_count;
    if (out_moe_touches)  *out_moe_touches  = ctx->moe_touches;
}
