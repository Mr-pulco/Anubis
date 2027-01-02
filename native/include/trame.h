#ifndef TRAME_H
#define TRAME_H

#include <stdint.h>
#include <stddef.h>

#ifdef __cplusplus
extern "C" {
#endif

#define TRAME_ABI_VERSION 1

typedef struct TrameBus TrameBus;

/* --- Événements génériques d'observation (ON_EVENT) --- */
typedef enum {
    TRAME_EVENT_NONE          = 0,
    TRAME_EVENT_THERMAL_ALERT = 1,
    TRAME_EVENT_CACHE_EVICT   = 2,
    TRAME_EVENT_EPOCH_BUMP    = 3,
    TRAME_EVENT_FALLBACK_TRIG = 4,
    TRAME_EVENT_USER_CUSTOM   = 1000
} TrameEventId;

typedef void (*TrameOnEventFn)(
    void*        mod_ctx,
    TrameEventId event_id,
    const void*  payload
);

/* --- Compaction en amont (Écume) --- */
typedef struct {
    const uint32_t* tokens;     /* Vue lecture seule vers les tokens du segment */
    uint32_t        token_len;
    uint8_t         pinned;     /* 1 = intouchable (système, Balises statiques, requête courante) */
    uint8_t         reserved[3];
} TrameContextSpan;

typedef struct {
    const uint32_t*         query_tokens;   /* Requête courante pour le scoring BM25 */
    uint32_t                query_len;
    const TrameContextSpan* spans;          /* Historique / chunks de contexte */
    size_t                  num_spans;
    uint32_t                token_budget;   /* Plafond imposé par Anubis */
    uint32_t                reserved;
} TramePrefillIn;

typedef struct {
    uint32_t* keep_indices;     /* Buffer pré-alloué par l'appelant (taille max = num_spans) */
    size_t    num_kept;         /* Nombre de spans retenus */
    uint32_t  resulting_tokens; /* Total des tokens après compaction */
    uint32_t  reserved;
} TramePrefillOut;

/* 0. Hook ON_PREFILL_START : fourni par Écume (renvoie 0 en succès, < 0 en erreur) */
typedef int (*TrameOnPrefillStartFn)(
    void*                 module_ctx,
    const TramePrefillIn* in,
    TramePrefillOut*      out
);

/* --- Vue lecture seule post-prefill (Mire & Sillage) --- */
typedef struct {
    const float* hidden_state;
    uint32_t     d_model;
    uint32_t     vocab_size;
    const float* logits;         /* Logits post-prefill (Niveau 1 : si disponibles) */
    const void*  lm_head_data;
    size_t       lm_head_stride;
    uint32_t     lm_head_dtype;
    uint32_t     kv_seq_len;
    uint32_t     kv_dim;
    uint64_t     kv_epoch;       /* Garde d'époque atomique (pair = stable, impair = mutation) */
    const volatile uint64_t* kv_epoch_ptr; /* Pointeur atomique optionnel pour vérification début/fin */
} TrameFrameView;

/* 1. Hook ON_KV_QUERY : fourni par Sillage (ou fallback natif d'Anubis) */
typedef float (*TrameKvSpanDotFn)(
    void*        kv_mod_ctx,
    const float* query_vec,
    uint32_t     d_model,
    uint32_t     span_start,
    uint32_t     span_end
);

/* 2. Hook ON_KV_COMMIT : notifie Sillage que de nouveaux blocs K/V sont figés */
typedef void (*TrameKvCommitFn)(
    void*    kv_mod_ctx,
    uint32_t start_pos,
    uint32_t num_tokens
);

/* 3. Hook ON_PREFILL_END : déclenche Mire (ou tout autre module de décision réflexe)
 *    Retourne 1 si le module intercepte la sortie (pointage validé), 0 pour continuer en auto-régression. */
typedef int (*TrameOnPrefillFn)(
    void*                 mod_ctx,
    const TrameBus*       bus,
    const TrameFrameView* frame
);

/* 4. Hook ON_STEP_COMPLETE : télémétrie / régulation post-itération */
typedef void (*TrameOnStepFn)(
    void*    mod_ctx,
    float    entropy,
    uint32_t tokens_emitted
);

/* Table de hooks statique initialisée au démarrage d'Anubis */
struct TrameBus {
    uint32_t              abi_version;
    uint32_t              struct_size;

    /* Slot Compaction en amont (ex. Écume) */
    void*                 prefill_start_ctx;
    TrameOnPrefillStartFn on_prefill_start;

    /* Slot Mémoire / Compression (ex. Sillage) */
    void*                 kv_mod_ctx;
    TrameKvSpanDotFn      kv_span_dot;
    TrameKvCommitFn       kv_commit;

    /* Slot Décision Réflexe (ex. Mire) */
    void*                 prefill_mod_ctx;
    TrameOnPrefillFn      on_prefill_end;

    /* Slot Supervision / Télémétrie (ex. Gouverneur thermique, Thot) */
    void*                 step_mod_ctx;
    TrameOnStepFn         on_step_complete;

    /* Slot Observation générique (extensible sans modifier trame.h) */
    void*                 event_mod_ctx;
    TrameOnEventFn        on_event;
};

#define TRAME_EMIT_EVENT(bus_ptr, evt_id, payload_ptr) \
    do { \
        if ((bus_ptr) && (bus_ptr)->on_event) { \
            (bus_ptr)->on_event((bus_ptr)->event_mod_ctx, (evt_id), (payload_ptr)); \
        } \
    } while (0)

/* Helpers exposés par trame_bus.c */
void            trame_bus_init_defaults(TrameBus* bus);
const TrameBus* trame_bus_global(void);
uint64_t        trame_kv_epoch_load(void);
void            trame_kv_epoch_begin_mutation(void);
void            trame_kv_epoch_end_mutation(void);
const volatile uint64_t* trame_kv_epoch_ptr(void);

#ifdef __cplusplus
}
#endif

#endif /* TRAME_H */
