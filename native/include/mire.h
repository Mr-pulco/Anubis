#ifndef MIRE_H
#define MIRE_H

#include <stdint.h>
#include <stddef.h>
#include "trame.h"
#include "anubis_types.h"

#ifdef __cplusplus
extern "C" {
#endif

typedef enum {
    MIRE_BALISE_STATIC_ID    = 0, /* Évaluée par slicing de lm_head ou masquage de logits (Niveau 1) */
    MIRE_BALISE_DYNAMIC_SPAN = 1, /* Évaluée via bus->kv_span_dot (Niveau 3) */
    MIRE_BALISE_FALLBACK     = 2  /* Balise explicite de sortie vers l'auto-régression */
} MireBaliseKind;

typedef struct {
    uint32_t       id;
    uint32_t       kind;     /* MireBaliseKind (uint32_t pour alignement ABI strict Go/C) */
    uint32_t       token_id; /* Utilisé pour STATIC_ID et FALLBACK */
    uint32_t       start;    /* Index token début pour DYNAMIC_SPAN */
    uint32_t       end;      /* Index token fin pour DYNAMIC_SPAN */
} MireBalise;

typedef struct {
    uint32_t selected_id;
    float    top1_prob;
    float    top2_prob;
    float    margin;
    uint8_t  trigger_autoreg;      /* 1 si margin < threshold ou BALISE_FALLBACK pointée */
    uint8_t  retry_epoch_mismatch; /* 1 si kv_epoch a changé pendant la lecture */
    uint16_t reserved;
} MireResult;

/*
 * Codes de retour :
 *  0 = succès
 * -1 = paramètre invalide
 * -2 = conflit d'époque détecté (kv_epoch a changé pendant l'appel)
 * -7 = backend llama non actif ou logits indisponibles
 */
int mire_eval(
    const TrameBus*       bus,
    const TrameFrameView* frame,
    const MireBalise*     balises,
    size_t                num_balises,
    float                 margin_threshold, /* 0.05f par défaut */
    MireResult*           out
);

/* API plate exportée par anubis_core.dll pour l'orchestrateur Go (syscall.LazyProc) */
ANUBIS_API int32_t anubis_mire_eval(
    const MireBalise* balises,
    uint32_t          num_balises,
    uint32_t          margin_threshold_milli, /* ex: 50 => 0.05f */
    MireResult*       out
);

#ifdef __cplusplus
}
#endif

#endif /* MIRE_H */
