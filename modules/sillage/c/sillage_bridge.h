#ifndef SILLAGE_BRIDGE_H
#define SILLAGE_BRIDGE_H

#include <stdint.h>
#include <stddef.h>

#ifdef __cplusplus
extern "C" {
#endif

#if defined(_WIN32)
  #define SILLAGE_API __declspec(dllexport)
#else
  #define SILLAGE_API __attribute__((visibility("default")))
#endif

/* Codes de statut retournés sans allocation ni exception. */
typedef enum {
    SILLAGE_OK          =  0,
    SILLAGE_ERR_OOM     = -1,
    SILLAGE_ERR_ALIGN   = -2, /* Buffer non aligné sur 64 octets */
    SILLAGE_ERR_INVALID = -3,
    SILLAGE_ERR_EMPTY   =  1  /* Bloc entièrement vide (court-circuit) */
} sillage_status_t;

/* Mode polymorphe d'une zone de 64 éléments (spec Sillage v1). */
typedef enum {
    SILLAGE_MODE_EMPTY  = 0, /* 00 : rien à lire */
    SILLAGE_MODE_SPARSE = 1, /* 01 : bitmask 64 bits + POPCNT */
    SILLAGE_MODE_RAW    = 2, /* 10 : données brutes denses */
    SILLAGE_MODE_RUN    = 3  /* 11 : valeur constante unique */
} sillage_mode_t;

/* Vue zéro-copie sur une tranche mémoire (alignée 64 octets pour le cache / DMA). */
typedef struct {
    const void* ptr;       /* Pointeur direct dans l'arène mmap ou le buffer L1/L2 */
    uint32_t    len_bytes; /* Longueur utile en octets */
    uint16_t    stride;    /* Pas en octets (0 si contigu) */
    uint8_t     mode;      /* sillage_mode_t */
    uint8_t     precision; /* Plan de bits actif : 0 = MSB seul, 1 = MSB+LSB */
} sillage_span_t;

/* Descripteur d'un expert MoE prêt pour un transfert DMA (ou court-circuit). */
typedef struct {
    uint64_t       mask;       /* Bitmask de présence des sous-blocs de l'expert */
    sillage_span_t payload;    /* Vue zéro-copie vers les poids/blocs actifs */
    uint32_t       expert_id;  /* Identifiant logique de l'expert */
    uint32_t       layer_id;   /* Couche du modèle */
    uint8_t        is_cold;    /* 1 = peut être évincé de la VRAM sans réécriture */
    uint8_t        reserved[7];
} sillage_expert_view_t;

/* Contexte opaque gérant l'arène mémoire partagée et les tables de zones. */
typedef struct sillage_ctx sillage_ctx_t;

/* Initialise une arène partagée pré-allouée (base_ptr doit être aligné sur 64 octets). */
SILLAGE_API sillage_ctx_t* sillage_init(void* base_ptr, size_t capacity_bytes);
SILLAGE_API void           sillage_destroy(sillage_ctx_t* ctx);

/* --- 1. KV Cache Progressif (Bit-Slicing MSB -> LSB) --- */

SILLAGE_API sillage_status_t sillage_kv_register_block(
    sillage_ctx_t* ctx,
    uint32_t       layer_id,
    uint32_t       token_block_idx,
    const void*    msb_ptr,
    uint32_t       msb_len_bytes,
    const void*    lsb_ptr,
    uint32_t       lsb_len_bytes,
    uint8_t        mode
);

SILLAGE_API sillage_status_t sillage_kv_acquire_msb(
    sillage_ctx_t*  ctx,
    uint32_t        layer_id,
    uint32_t        token_block_idx,
    sillage_span_t* out_msb_span
);

SILLAGE_API sillage_status_t sillage_kv_refine_lsb(
    sillage_ctx_t*  ctx,
    uint32_t        layer_id,
    uint32_t        token_block_idx,
    uint64_t        attention_mask,
    void*           dst_l1_aligned64
);

/* --- 2. Swap d'Experts MoE (DDR4 <-> VRAM) --- */

SILLAGE_API sillage_status_t sillage_moe_register_expert(
    sillage_ctx_t* ctx,
    uint32_t       layer_id,
    uint32_t       expert_id,
    uint64_t       mask,
    const void*    payload_ptr,
    uint32_t       len_bytes,
    uint8_t        mode,
    uint8_t        is_cold
);

SILLAGE_API sillage_status_t sillage_moe_get_expert_view(
    sillage_ctx_t*         ctx,
    uint32_t               layer_id,
    uint32_t               expert_id,
    sillage_expert_view_t* out_view
);

SILLAGE_API void sillage_moe_release_expert(
    sillage_ctx_t* ctx,
    uint32_t       layer_id,
    uint32_t       expert_id
);

/* --- 3. Hooks runtime dynamiques (chargés via LoadLibrary depuis llama.dll) --- */

SILLAGE_API sillage_ctx_t* sillage_runtime_init(size_t arena_bytes);
SILLAGE_API void           sillage_runtime_destroy(sillage_ctx_t* ctx);
SILLAGE_API void           sillage_runtime_on_decode(sillage_ctx_t* ctx, uint32_t n_tokens, uint32_t n_past);
SILLAGE_API void           sillage_runtime_on_kv_store(sillage_ctx_t* ctx, uint32_t layer_id, uint32_t block_idx, const void* msb_ptr, uint32_t msb_len, const void* lsb_ptr, uint32_t lsb_len);
SILLAGE_API void           sillage_runtime_on_moe_touch(sillage_ctx_t* ctx, uint32_t layer_id, uint32_t expert_id, const void* payload_ptr, uint32_t len_bytes);
SILLAGE_API uint32_t       sillage_runtime_predict_next_expert(sillage_ctx_t* ctx, uint32_t layer_id, uint32_t cur_expert_id, uint32_t* out_top2);
SILLAGE_API void           sillage_runtime_stats(sillage_ctx_t* ctx, uint64_t* out_decode_calls, uint64_t* out_kv_blocks, uint64_t* out_moe_touches);

/* --- 4. Noyaux AVX2/FMA fusionnés I-Quant (Dequant + Dot-Product) --- */
SILLAGE_API float sillage_vec_dot_iq4_nl_f32_avx2(const void* iq4_blocks, const float* x_f32, size_t n_blocks);
SILLAGE_API float sillage_vec_dot_iq4_xs_f32_avx2(const void* iq4_xs_blocks, const float* x_f32, size_t n_super_blocks);

#ifdef __cplusplus
}
#endif

#endif /* SILLAGE_BRIDGE_H */
