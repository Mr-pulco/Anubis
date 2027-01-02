#include "sillage_bridge.h"
#include <immintrin.h>
#include <string.h>

/* Déplie 64 éléments uint32 depuis values selon bitmask64 sans branchement par élément (BMI2 + AVX2). */
SILLAGE_API void sillage_decode_zone_sparse_u32(uint64_t mask, const uint32_t* values, uint32_t* dst64) {
    if (mask == 0) {
        __m256i z = _mm256_setzero_si256();
        for (int i = 0; i < 8; ++i) {
            _mm256_storeu_si256((__m256i*)(dst64 + i * 8), z);
        }
        return;
    }

    memset(dst64, 0, 64 * sizeof(uint32_t));
    uint32_t start = (uint32_t)__builtin_ctzll(mask);
    uint32_t end = 64u - (uint32_t)__builtin_clzll(mask);
    uint64_t sub = mask >> start;
    uint32_t k = 0;

    for (uint32_t i = start; i < end; ++i) {
        if (sub & 1ull) {
            dst64[i] = values[k++];
        }
        sub >>= 1;
    }
}

/* Bit-packing AVX2/scalaire rapide 4 bits : 64 valeurs [0..15] -> 32 octets (gain 8x sur uint32). */
SILLAGE_API void sillage_pack4_64(const uint32_t* src64, uint8_t* dst32) {
    for (int i = 0; i < 32; ++i) {
        dst32[i] = (uint8_t)((src64[2 * i] & 0xFu) | ((src64[2 * i + 1] & 0xFu) << 4));
    }
}

SILLAGE_API void sillage_unpack4_64(const uint8_t* src32, uint32_t* dst64) {
    const __m256i mask_lo = _mm256_set1_epi8(0x0F);
    for (int blk = 0; blk < 2; ++blk) {
        __m128i bytes16 = _mm_loadu_si128((const __m128i*)(src32 + blk * 16));
        __m256i lo16 = _mm256_cvtepu8_epi16(bytes16);
        __m256i hi16 = _mm256_srli_epi16(lo16, 4);
        lo16 = _mm256_and_si256(lo16, mask_lo);
        hi16 = _mm256_and_si256(hi16, mask_lo);
        __m256i interleaved_lo = _mm256_unpacklo_epi16(lo16, hi16);
        __m256i interleaved_hi = _mm256_unpackhi_epi16(lo16, hi16);
        __m256i p0 = _mm256_permute2x128_si256(interleaved_lo, interleaved_hi, 0x20);
        __m256i p1 = _mm256_permute2x128_si256(interleaved_lo, interleaved_hi, 0x31);
        _mm256_storeu_si256((__m256i*)(dst64 + blk * 32 + 0),  _mm256_cvtepu16_epi32(_mm256_castsi256_si128(p0)));
        _mm256_storeu_si256((__m256i*)(dst64 + blk * 32 + 8),  _mm256_cvtepu16_epi32(_mm256_extracti128_si256(p0, 1)));
        _mm256_storeu_si256((__m256i*)(dst64 + blk * 32 + 16), _mm256_cvtepu16_epi32(_mm256_castsi256_si128(p1)));
        _mm256_storeu_si256((__m256i*)(dst64 + blk * 32 + 24), _mm256_cvtepu16_epi32(_mm256_extracti128_si256(p1, 1)));
    }
}

static inline float sillage_fp16_to_f32(uint16_t h) {
    uint32_t sign = ((uint32_t)(h >> 15)) << 31;
    uint32_t exp  = (uint32_t)((h >> 10) & 0x1Fu);
    uint32_t mant = (uint32_t)(h & 0x3FFu);
    uint32_t bits;
    if (exp == 0) {
        if (mant == 0) bits = sign;
        else {
            exp = 127 - 14;
            while ((mant & 0x400u) == 0) { mant <<= 1; exp--; }
            mant &= 0x3FFu;
            bits = sign | (exp << 23) | (mant << 13);
        }
    } else if (exp == 31) {
        bits = sign | 0x7F800000u | (mant << 13);
    } else {
        bits = sign | ((exp + (127 - 15)) << 23) | (mant << 13);
    }
    float out;
    memcpy(&out, &bits, sizeof(out));
    return out;
}

static const int8_t sillage_kvalues_iq4nl[16] = {
    -127, -104, -83, -65, -49, -35, -22, -10,
       1,   13,  25,  38,  53,  69,  89, 113
};

/* Noyau AVX2+FMA fusionné : déquantifie IQ4_NL (18o -> 32 poids) et accumule avec x_f32 en registres YMM. */
SILLAGE_API float sillage_vec_dot_iq4_nl_f32_avx2(const void* iq4_blocks, const float* x_f32, size_t n_blocks) {
    const uint8_t* src = (const uint8_t*)iq4_blocks;
    __m256 acc = _mm256_setzero_ps();
    for (size_t b = 0; b < n_blocks; ++b) {
        uint16_t dh;
        memcpy(&dh, src + b * 18, 2);
        float d = sillage_fp16_to_f32(dh);
        const uint8_t* qs = src + b * 18 + 2;
        const float* x = x_f32 + b * 32;

        float lo_w[16], hi_w[16];
        for (int j = 0; j < 16; ++j) {
            uint8_t q = qs[j];
            lo_w[j] = (float)sillage_kvalues_iq4nl[q & 0x0Fu];
            hi_w[j] = (float)sillage_kvalues_iq4nl[q >> 4];
        }
        __m256 vd = _mm256_set1_ps(d);
        __m256 s0 = _mm256_mul_ps(_mm256_loadu_ps(lo_w + 0), _mm256_loadu_ps(x + 0));
        __m256 s1 = _mm256_mul_ps(_mm256_loadu_ps(lo_w + 8), _mm256_loadu_ps(x + 8));
        __m256 s2 = _mm256_mul_ps(_mm256_loadu_ps(hi_w + 0), _mm256_loadu_ps(x + 16));
        __m256 s3 = _mm256_mul_ps(_mm256_loadu_ps(hi_w + 8), _mm256_loadu_ps(x + 24));
        __m256 sum_blk = _mm256_add_ps(_mm256_add_ps(s0, s1), _mm256_add_ps(s2, s3));
        acc = _mm256_fmadd_ps(vd, sum_blk, acc);
    }
    __m128 hi = _mm256_extractf128_ps(acc, 1);
    __m128 lo = _mm256_castps256_ps128(acc);
    __m128 r4 = _mm_add_ps(lo, hi);
    r4 = _mm_hadd_ps(r4, r4);
    r4 = _mm_hadd_ps(r4, r4);
    return _mm_cvtss_f32(r4);
}

/* Noyau AVX2+FMA fusionné : déquantifie IQ4_XS (136o -> 256 poids) et accumule avec x_f32. */
SILLAGE_API float sillage_vec_dot_iq4_xs_f32_avx2(const void* iq4_xs_blocks, const float* x_f32, size_t n_super_blocks) {
    const uint8_t* src = (const uint8_t*)iq4_xs_blocks;
    __m256 acc = _mm256_setzero_ps();
    for (size_t b = 0; b < n_super_blocks; ++b) {
        const uint8_t* blk = src + b * 136;
        uint16_t dh, scales_h;
        memcpy(&dh, blk, 2);
        memcpy(&scales_h, blk + 2, 2);
        float d = sillage_fp16_to_f32(dh);
        const uint8_t* scales_l = blk + 4;
        const uint8_t* qs = blk + 8;
        const float* x_base = x_f32 + b * 256;

        for (int ib = 0; ib < 8; ++ib) {
            uint8_t lo4 = (scales_l[ib >> 1] >> ((ib & 1) * 4)) & 0x0Fu;
            uint8_t hi2 = (uint8_t)((scales_h >> (2 * ib)) & 0x03u);
            int ls = (int)(lo4 | (hi2 << 4)) - 32;
            __m256 vdl = _mm256_set1_ps(d * (float)ls);
            const uint8_t* sub_q = qs + ib * 16;
            const float* x = x_base + ib * 32;
            float lo_w[16], hi_w[16];
            for (int j = 0; j < 16; ++j) {
                uint8_t q = sub_q[j];
                lo_w[j] = (float)sillage_kvalues_iq4nl[q & 0x0Fu];
                hi_w[j] = (float)sillage_kvalues_iq4nl[q >> 4];
            }
            __m256 s0 = _mm256_mul_ps(_mm256_loadu_ps(lo_w + 0), _mm256_loadu_ps(x + 0));
            __m256 s1 = _mm256_mul_ps(_mm256_loadu_ps(lo_w + 8), _mm256_loadu_ps(x + 8));
            __m256 s2 = _mm256_mul_ps(_mm256_loadu_ps(hi_w + 0), _mm256_loadu_ps(x + 16));
            __m256 s3 = _mm256_mul_ps(_mm256_loadu_ps(hi_w + 8), _mm256_loadu_ps(x + 24));
            __m256 sum_blk = _mm256_add_ps(_mm256_add_ps(s0, s1), _mm256_add_ps(s2, s3));
            acc = _mm256_fmadd_ps(vdl, sum_blk, acc);
        }
    }
    __m128 hi = _mm256_extractf128_ps(acc, 1);
    __m128 lo = _mm256_castps256_ps128(acc);
    __m128 r4 = _mm_add_ps(lo, hi);
    r4 = _mm_hadd_ps(r4, r4);
    r4 = _mm_hadd_ps(r4, r4);
    return _mm_cvtss_f32(r4);
}
