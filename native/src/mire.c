#include "../include/mire.h"
#include <math.h>
#include <string.h>

#define MIRE_MAX_STACK_BALISES 256
#define MIRE_NEG_INF (-1e30f)

extern int anubis_llama_get_frame_view(TrameFrameView* out_frame);
extern int anubis_llama_mire_score_tokens(const int32_t* token_ids, uint32_t n_tokens, float* out_scores);

static inline uint64_t read_epoch_begin(const TrameFrameView* frame) {
    if (frame->kv_epoch_ptr) {
        return __atomic_load_n(frame->kv_epoch_ptr, __ATOMIC_ACQUIRE);
    }
    return frame->kv_epoch;
}

int mire_eval(
    const TrameBus*       bus,
    const TrameFrameView* frame,
    const MireBalise*     balises,
    size_t                num_balises,
    float                 margin_threshold,
    MireResult*           out
) {
    if (!bus || !frame || !balises || num_balises == 0 || !out) {
        return ANUBIS_ERR_INVALID_ARG;
    }
    if (num_balises > MIRE_MAX_STACK_BALISES) {
        return ANUBIS_ERR_INVALID_ARG;
    }
    memset(out, 0, sizeof(*out));

    uint64_t epoch_start = read_epoch_begin(frame);
    if (epoch_start & 1ULL) {
        out->retry_epoch_mismatch = 1;
        out->trigger_autoreg = 1;
        return -2;
    }

    float scores[MIRE_MAX_STACK_BALISES];
    uint8_t valid[MIRE_MAX_STACK_BALISES];
    float max_score = MIRE_NEG_INF;
    size_t valid_count = 0;

    for (size_t i = 0; i < num_balises; i++) {
        const MireBalise* b = &balises[i];
        valid[i] = 0;
        scores[i] = MIRE_NEG_INF;

        if (b->kind == MIRE_BALISE_STATIC_ID || b->kind == MIRE_BALISE_FALLBACK) {
            if (frame->logits && b->token_id < frame->vocab_size) {
                float s = frame->logits[b->token_id];
                scores[i] = s;
                valid[i] = 1;
                if (s > max_score) max_score = s;
                valid_count++;
            }
        } else if (b->kind == MIRE_BALISE_DYNAMIC_SPAN) {
            if (bus->kv_span_dot && frame->hidden_state && frame->d_model > 0 && b->end > b->start) {
                float s = bus->kv_span_dot(bus->kv_mod_ctx, frame->hidden_state, frame->d_model, b->start, b->end);
                scores[i] = s;
                valid[i] = 1;
                if (s > max_score) max_score = s;
                valid_count++;
            }
        }
    }

    if (valid_count == 0) {
        out->trigger_autoreg = 1;
        return ANUBIS_ERR_NO_BACKEND;
    }

    /* Normalisation z-score par famille si STATIC et DYNAMIC coexistent (§2.1) */
    size_t n_stat = 0, n_dyn = 0;
    double sum_s = 0.0, sum_d = 0.0;
    for (size_t i = 0; i < num_balises; i++) {
        if (!valid[i]) continue;
        if (balises[i].kind == MIRE_BALISE_DYNAMIC_SPAN) {
            n_dyn++;
            sum_d += (double)scores[i];
        } else {
            n_stat++;
            sum_s += (double)scores[i];
        }
    }
    if (n_stat > 0 && n_dyn > 0) {
        double mean_s = sum_s / (double)n_stat;
        double mean_d = sum_d / (double)n_dyn;
        double var_s = 0.0, var_d = 0.0;
        for (size_t i = 0; i < num_balises; i++) {
            if (!valid[i]) continue;
            if (balises[i].kind == MIRE_BALISE_DYNAMIC_SPAN) {
                double diff = (double)scores[i] - mean_d;
                var_d += diff * diff;
            } else {
                double diff = (double)scores[i] - mean_s;
                var_s += diff * diff;
            }
        }
        double std_s = n_stat > 1 ? sqrt(var_s / (double)n_stat) : 1.0;
        double std_d = n_dyn  > 1 ? sqrt(var_d / (double)n_dyn)  : 1.0;
        if (std_s < 1e-4) std_s = 1.0;
        if (std_d < 1e-4) std_d = 1.0;
        max_score = MIRE_NEG_INF;
        for (size_t i = 0; i < num_balises; i++) {
            if (!valid[i]) continue;
            if (balises[i].kind == MIRE_BALISE_DYNAMIC_SPAN) {
                scores[i] = (float)(((double)scores[i] - mean_d) / std_d);
            } else {
                scores[i] = (float)(((double)scores[i] - mean_s) / std_s);
            }
            if (scores[i] > max_score) max_score = scores[i];
        }
    }

    /* Softmax restreint aux Balises valides */
    float probs[MIRE_MAX_STACK_BALISES];
    double sum_exp = 0.0;
    for (size_t i = 0; i < num_balises; i++) {
        if (!valid[i]) {
            probs[i] = 0.0f;
            continue;
        }
        float e = expf(scores[i] - max_score);
        probs[i] = e;
        sum_exp += (double)e;
    }

    if (sum_exp <= 0.0) {
        out->trigger_autoreg = 1;
        return ANUBIS_ERR_INVALID_ARG;
    }

    size_t top1_idx = 0;
    float  top1_p   = -1.0f;
    float  top2_p   = 0.0f;

    for (size_t i = 0; i < num_balises; i++) {
        if (!valid[i]) continue;
        float p = (float)((double)probs[i] / sum_exp);
        if (p > top1_p) {
            top2_p = (top1_p >= 0.0f) ? top1_p : 0.0f;
            top1_p = p;
            top1_idx = i;
        } else if (p > top2_p) {
            top2_p = p;
        }
    }

    uint64_t epoch_end = read_epoch_begin(frame);
    if (epoch_end != epoch_start || (epoch_end & 1ULL)) {
        out->retry_epoch_mismatch = 1;
        out->trigger_autoreg = 1;
        return -2;
    }

    out->selected_id = balises[top1_idx].id;
    out->top1_prob   = top1_p;
    out->top2_prob   = top2_p;
    out->margin      = top1_p - top2_p;
    out->trigger_autoreg = (out->margin < margin_threshold || balises[top1_idx].kind == MIRE_BALISE_FALLBACK) ? 1 : 0;

    if (out->trigger_autoreg) {
        TRAME_EMIT_EVENT(bus, TRAME_EVENT_FALLBACK_TRIG, out);
    }

    return 0;
}

ANUBIS_API int32_t anubis_mire_eval(
    const MireBalise* balises,
    uint32_t          num_balises,
    uint32_t          margin_threshold_milli,
    MireResult*       out
) {
    if (!balises || num_balises == 0 || !out) {
        return ANUBIS_ERR_INVALID_ARG;
    }
    TrameFrameView frame;
    if (anubis_llama_get_frame_view(&frame) != ANUBIS_OK) {
        memset(out, 0, sizeof(*out));
        out->trigger_autoreg = 1;
        return ANUBIS_ERR_NO_BACKEND;
    }
    float threshold = (float)margin_threshold_milli / 1000.0f;
    /* Voie rapide Niveau 2 : si lm_head slicing est disponible et aucune balise dynamique,
     * calculer uniquement les N logits des Balises sans toucher au buffer complet. */
    uint32_t n = num_balises <= MIRE_MAX_STACK_BALISES ? num_balises : MIRE_MAX_STACK_BALISES;
    int has_dyn = 0;
    int32_t tok_ids[MIRE_MAX_STACK_BALISES];
    float   sliced_scores[MIRE_MAX_STACK_BALISES];
    for (uint32_t i = 0; i < n; i++) {
        if (balises[i].kind == MIRE_BALISE_DYNAMIC_SPAN) {
            has_dyn = 1;
            break;
        }
        tok_ids[i] = (int32_t)balises[i].token_id;
    }
    if (!has_dyn && n > 0 && anubis_llama_mire_score_tokens(tok_ids, n, sliced_scores) >= 0) {
        /* Softmax direct sur les N scores slicés sans lecture du vocabulaire complet */
        float max_s = MIRE_NEG_INF;
        for (uint32_t i = 0; i < n; i++) {
            if (sliced_scores[i] > max_s) max_s = sliced_scores[i];
        }
        float probs[MIRE_MAX_STACK_BALISES];
        double sum_exp = 0.0;
        for (uint32_t i = 0; i < n; i++) {
            float e = expf(sliced_scores[i] - max_s);
            probs[i] = e;
            sum_exp += (double)e;
        }
        if (sum_exp > 0.0) {
            uint32_t top1_idx = 0;
            float top1_p = -1.0f, top2_p = 0.0f;
            for (uint32_t i = 0; i < n; i++) {
                float p = (float)((double)probs[i] / sum_exp);
                if (p > top1_p) {
                    top2_p = (top1_p >= 0.0f) ? top1_p : 0.0f;
                    top1_p = p;
                    top1_idx = i;
                } else if (p > top2_p) {
                    top2_p = p;
                }
            }
            memset(out, 0, sizeof(*out));
            out->selected_id = balises[top1_idx].id;
            out->top1_prob = top1_p;
            out->top2_prob = top2_p;
            out->margin = top1_p - top2_p;
            out->trigger_autoreg = (out->margin < threshold || balises[top1_idx].kind == MIRE_BALISE_FALLBACK) ? 1 : 0;
            if (out->trigger_autoreg) {
                TRAME_EMIT_EVENT(trame_bus_global(), TRAME_EVENT_FALLBACK_TRIG, out);
            }
            return 0;
        }
    }
    return (int32_t)mire_eval(trame_bus_global(), &frame, balises, (size_t)num_balises, threshold, out);
}
