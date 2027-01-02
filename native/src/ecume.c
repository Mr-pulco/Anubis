#include "../include/ecume.h"
#include <math.h>
#include <string.h>

#define ECUME_MAX_SPANS       1024
#define ECUME_MAX_QUERY_TERMS 128

typedef struct {
    uint32_t idx;
    float    score;
} EcumeScoredSpan;

static int span_contains_token(const TrameContextSpan* sp, uint32_t tok, uint32_t* out_tf) {
    uint32_t tf = 0;
    if (!sp || !sp->tokens) {
        *out_tf = 0;
        return 0;
    }
    for (uint32_t i = 0; i < sp->token_len; i++) {
        if (sp->tokens[i] == tok) tf++;
    }
    *out_tf = tf;
    return tf > 0;
}

static void sort_scored_desc(EcumeScoredSpan* arr, size_t n) {
    /* Tri par insertion décroissante (rapide et zéro allocation pour <= 1024 spans) */
    for (size_t i = 1; i < n; i++) {
        EcumeScoredSpan key = arr[i];
        size_t j = i;
        while (j > 0 && arr[j - 1].score < key.score) {
            arr[j] = arr[j - 1];
            j--;
        }
        arr[j] = key;
    }
}

int ecume_on_prefill_start(
    void*                 module_ctx,
    const TramePrefillIn* in,
    TramePrefillOut*      out
) {
    (void)module_ctx;
    if (!in || !out || !out->keep_indices) return -1;
    out->num_kept = 0;
    out->resulting_tokens = 0;
    if (in->num_spans == 0 || !in->spans) return 0;

    size_t n = in->num_spans;
    if (n > ECUME_MAX_SPANS) n = ECUME_MAX_SPANS;

    uint8_t selected[ECUME_MAX_SPANS];
    memset(selected, 0, n);

    uint32_t used_tokens = 0;
    double   total_unpinned_len = 0.0;
    size_t   unpinned_count = 0;

    /* 1. Protéger tous les segments pinned = 1 avant tout calcul BM25 */
    for (size_t i = 0; i < n; i++) {
        if (in->spans[i].pinned) {
            selected[i] = 1;
            used_tokens += in->spans[i].token_len;
        } else {
            total_unpinned_len += (double)in->spans[i].token_len;
            unpinned_count++;
        }
    }

    if (unpinned_count > 0 && used_tokens < in->token_budget) {
        double avgdl = total_unpinned_len / (double)unpinned_count;
        if (avgdl < 1.0) avgdl = 1.0;

        /* Déduplication simple des termes de requête sur la stack */
        uint32_t qterms[ECUME_MAX_QUERY_TERMS];
        uint32_t qlen = 0;
        if (in->query_tokens && in->query_len > 0) {
            uint32_t lim = in->query_len < ECUME_MAX_QUERY_TERMS ? in->query_len : ECUME_MAX_QUERY_TERMS;
            for (uint32_t qi = 0; qi < lim; qi++) {
                uint32_t t = in->query_tokens[qi];
                int dup = 0;
                for (uint32_t k = 0; k < qlen; k++) {
                    if (qterms[k] == t) { dup = 1; break; }
                }
                if (!dup) qterms[qlen++] = t;
            }
        }

        /* Document frequency df(t) sur les spans non épinglés */
        uint32_t df[ECUME_MAX_QUERY_TERMS];
        for (uint32_t k = 0; k < qlen; k++) {
            uint32_t cnt = 0;
            for (size_t i = 0; i < n; i++) {
                if (selected[i]) continue;
                uint32_t tf = 0;
                if (span_contains_token(&in->spans[i], qterms[k], &tf)) {
                    cnt++;
                }
            }
            df[k] = cnt;
        }

        const float k1 = 1.5f;
        const float b  = 0.75f;
        EcumeScoredSpan cands[ECUME_MAX_SPANS];
        size_t num_cands = 0;

        for (size_t i = 0; i < n; i++) {
            if (selected[i]) continue;
            float score = 0.0f;
            float dl = (float)in->spans[i].token_len;
            for (uint32_t k = 0; k < qlen; k++) {
                uint32_t tf = 0;
                if (!span_contains_token(&in->spans[i], qterms[k], &tf)) continue;
                float n_f = (float)unpinned_count;
                float df_f = (float)df[k];
                float idf = logf(((n_f - df_f + 0.5f) / (df_f + 0.5f)) + 1.0f);
                float tf_f = (float)tf;
                float denom = tf_f + k1 * (1.0f - b + b * (dl / (float)avgdl));
                score += idf * ((tf_f * (k1 + 1.0f)) / (denom > 0.0f ? denom : 1.0f));
            }
            /* Léger bonus de récence pour départager les égalités */
            score += 0.001f * ((float)i / (float)(n > 0 ? n : 1));
            cands[num_cands].idx = (uint32_t)i;
            cands[num_cands].score = score;
            num_cands++;
        }

        sort_scored_desc(cands, num_cands);

        for (size_t c = 0; c < num_cands; c++) {
            uint32_t idx = cands[c].idx;
            uint32_t len = in->spans[idx].token_len;
            if (used_tokens + len <= in->token_budget) {
                selected[idx] = 1;
                used_tokens += len;
            }
        }
    }

    /* 3. Restitution strictement triée par ordre chronologique croissant */
    for (size_t i = 0; i < n; i++) {
        if (selected[i]) {
            out->keep_indices[out->num_kept++] = (uint32_t)i;
        }
    }
    out->resulting_tokens = used_tokens;
    return 0;
}

ANUBIS_API int32_t anubis_ecume_compact(
    const uint32_t*         query_tokens,
    uint32_t                query_len,
    const TrameContextSpan* spans,
    uint32_t                num_spans,
    uint32_t                token_budget,
    uint32_t*               out_keep_indices,
    uint32_t*               out_num_kept,
    uint32_t*               out_resulting_tokens
) {
    if (!out_keep_indices || !out_num_kept || !out_resulting_tokens) {
        return ANUBIS_ERR_INVALID_ARG;
    }
    TramePrefillIn in = {
        .query_tokens = query_tokens,
        .query_len    = query_len,
        .spans        = spans,
        .num_spans    = (size_t)num_spans,
        .token_budget = token_budget,
        .reserved     = 0
    };
    TramePrefillOut out = {
        .keep_indices     = out_keep_indices,
        .num_kept         = 0,
        .resulting_tokens = 0,
        .reserved         = 0
    };
    int rc = ecume_on_prefill_start(NULL, &in, &out);
    *out_num_kept = (uint32_t)out.num_kept;
    *out_resulting_tokens = out.resulting_tokens;
    return (int32_t)rc;
}
