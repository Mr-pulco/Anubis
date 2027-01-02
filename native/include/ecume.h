#ifndef ECUME_H
#define ECUME_H

#include <stdint.h>
#include <stddef.h>
#include "trame.h"
#include "anubis_types.h"

#ifdef __cplusplus
extern "C" {
#endif

/* Hook ON_PREFILL_START : compaction BM25 zero-copy respectant pinned=1 et l'ordre chronologique */
int ecume_on_prefill_start(
    void*                 module_ctx,
    const TramePrefillIn* in,
    TramePrefillOut*      out
);

/* API plate exportée par anubis_core.dll pour appel direct depuis Go (syscall) */
ANUBIS_API int32_t anubis_ecume_compact(
    const uint32_t*         query_tokens,
    uint32_t                query_len,
    const TrameContextSpan* spans,
    uint32_t                num_spans,
    uint32_t                token_budget,
    uint32_t*               out_keep_indices,
    uint32_t*               out_num_kept,
    uint32_t*               out_resulting_tokens
);

#ifdef __cplusplus
}
#endif

#endif /* ECUME_H */
