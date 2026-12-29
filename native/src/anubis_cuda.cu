/*
 * Anubis CUDA Backend — Double Buffering Asynchrone & Pinned Memory (Ampere sm_86)
 * Compilation cible Windows/Linux :
 *   nvcc -O3 -arch=sm_86 -shared -DANUBIS_BUILD_DLL anubis_cuda.cu -o anubis_cuda.dll
 */

#include <cuda_runtime.h>
#include <stdint.h>
#include <stddef.h>
#include "../include/anubis_types.h"

#ifdef __cplusplus
extern "C" {
#endif

__global__ void anubis_rmsnorm_kernel(const float* __restrict__ x,
                                      const float* __restrict__ weight,
                                      float* __restrict__ out,
                                      int n, float eps) {
    int idx = blockIdx.x * blockDim.x + threadIdx.x;
    if (idx >= n) return;
    /* Version élémentaire pour démonstration pipeline compute_stream */
    float val = x[idx];
    out[idx] = val * rsqrtf(val * val + eps) * weight[idx];
}

ANUBIS_API int32_t anubis_cuda_init_pool(DoubleBufferPool* pool, size_t buffer_bytes) {
    if (!pool || buffer_bytes == 0) return ANUBIS_ERR_INVALID_ARG;

    cudaError_t err;
    err = cudaMalloc(&pool->vram_buf_a, buffer_bytes);
    if (err != cudaSuccess) return ANUBIS_ERR_OOM_VRAM;

    err = cudaMalloc(&pool->vram_buf_b, buffer_bytes);
    if (err != cudaSuccess) {
        cudaFree(pool->vram_buf_a);
        return ANUBIS_ERR_OOM_VRAM;
    }

    err = cudaHostAlloc(&pool->pinned_host_buf, buffer_bytes, cudaHostAllocDefault);
    if (err != cudaSuccess) {
        cudaFree(pool->vram_buf_a);
        cudaFree(pool->vram_buf_b);
        return ANUBIS_ERR_OOM_RAM;
    }

    cudaStream_t compute_s = NULL;
    cudaStream_t dma_s = NULL;
    cudaStreamCreateWithFlags(&compute_s, cudaStreamNonBlocking);
    cudaStreamCreateWithFlags(&dma_s, cudaStreamNonBlocking);

    pool->compute_stream = (void*)compute_s;
    pool->dma_stream = (void*)dma_s;
    pool->buffer_bytes = buffer_bytes;
    pool->active_idx = 0;
    pool->cuda_enabled = 1;
    return ANUBIS_OK;
}

ANUBIS_API int32_t anubis_cuda_async_stage_next(DoubleBufferPool* pool, const void* host_src, size_t bytes) {
    if (!pool || !pool->cuda_enabled || !host_src || bytes > pool->buffer_bytes) {
        return ANUBIS_ERR_INVALID_ARG;
    }
    void* dst = (pool->active_idx == 0) ? pool->vram_buf_b : pool->vram_buf_a;
    cudaStream_t dma_s = (cudaStream_t)pool->dma_stream;
    cudaError_t err = cudaMemcpyAsync(dst, host_src, bytes, cudaMemcpyHostToDevice, dma_s);
    if (err != cudaSuccess) return ANUBIS_ERR_OOM_VRAM;
    return ANUBIS_OK;
}

ANUBIS_API int32_t anubis_cuda_swap_buffers(DoubleBufferPool* pool) {
    if (!pool || !pool->cuda_enabled) return ANUBIS_ERR_INVALID_ARG;
    cudaStreamSynchronize((cudaStream_t)pool->dma_stream);
    cudaStreamSynchronize((cudaStream_t)pool->compute_stream);
    pool->active_idx ^= 1;
    return ANUBIS_OK;
}

ANUBIS_API int32_t anubis_cuda_destroy_pool(DoubleBufferPool* pool) {
    if (!pool || !pool->cuda_enabled) return ANUBIS_OK;
    if (pool->compute_stream) cudaStreamDestroy((cudaStream_t)pool->compute_stream);
    if (pool->dma_stream) cudaStreamDestroy((cudaStream_t)pool->dma_stream);
    if (pool->vram_buf_a) cudaFree(pool->vram_buf_a);
    if (pool->vram_buf_b) cudaFree(pool->vram_buf_b);
    if (pool->pinned_host_buf) cudaFreeHost(pool->pinned_host_buf);
    pool->cuda_enabled = 0;
    return ANUBIS_OK;
}

#ifdef __cplusplus
}
#endif
