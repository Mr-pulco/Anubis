/*
 * Anubis CUDA Driver Bridge (nvcuda.dll)
 * Charge dynamiquement l'API Driver CUDA NVIDIA sans dépendance MSVC ni nvcc.
 * Fournit : contexte RTX 3050, cuMemAlloc_v2 (VRAM), cuMemAllocHost_v2 (Pinned DDR4),
 * deux CUstream non-bloquants (compute_stream & dma_stream) et transferts cuMemcpyHtoDAsync_v2.
 */

#include "../include/anubis_types.h"
#include <stdint.h>
#include <stddef.h>
#include <string.h>

#ifdef _WIN32
  #define WIN32_LEAN_AND_MEAN
  #include <windows.h>
  #define CU_CALL __stdcall
#else
  #define CU_CALL
#endif

typedef int      CUresult;
typedef int      CUdevice;
typedef void*    CUcontext;
typedef void*    CUstream;
typedef uint64_t CUdeviceptr;

#define CUDA_SUCCESS 0
#define CU_STREAM_NON_BLOCKING 0x1

typedef CUresult (CU_CALL *pfn_cuInit)(unsigned int flags);
typedef CUresult (CU_CALL *pfn_cuDeviceGet)(CUdevice* dev, int ordinal);
typedef CUresult (CU_CALL *pfn_cuCtxCreate_v2)(CUcontext* pctx, unsigned int flags, CUdevice dev);
typedef CUresult (CU_CALL *pfn_cuCtxDestroy_v2)(CUcontext ctx);
typedef CUresult (CU_CALL *pfn_cuCtxSetCurrent)(CUcontext ctx);
typedef CUresult (CU_CALL *pfn_cuMemGetInfo_v2)(size_t* free_bytes, size_t* total_bytes);
typedef CUresult (CU_CALL *pfn_cuMemAlloc_v2)(CUdeviceptr* dptr, size_t bytesize);
typedef CUresult (CU_CALL *pfn_cuMemFree_v2)(CUdeviceptr dptr);
typedef CUresult (CU_CALL *pfn_cuMemAllocHost_v2)(void** pp, size_t bytesize);
typedef CUresult (CU_CALL *pfn_cuMemFreeHost)(void* p);
typedef CUresult (CU_CALL *pfn_cuStreamCreate)(CUstream* phStream, unsigned int flags);
typedef CUresult (CU_CALL *pfn_cuStreamDestroy_v2)(CUstream hStream);
typedef CUresult (CU_CALL *pfn_cuStreamSynchronize)(CUstream hStream);
typedef CUresult (CU_CALL *pfn_cuMemcpyHtoDAsync_v2)(CUdeviceptr dstDevice, const void* srcHost, size_t ByteCount, CUstream hStream);

typedef struct {
#ifdef _WIN32
    HMODULE lib;
#endif
    int loaded;
    CUdevice dev;
    CUcontext ctx;
    pfn_cuInit cuInit;
    pfn_cuDeviceGet cuDeviceGet;
    pfn_cuCtxCreate_v2 cuCtxCreate;
    pfn_cuCtxDestroy_v2 cuCtxDestroy;
    pfn_cuCtxSetCurrent cuCtxSetCurrent;
    pfn_cuMemGetInfo_v2 cuMemGetInfo;
    pfn_cuMemAlloc_v2 cuMemAlloc;
    pfn_cuMemFree_v2 cuMemFree;
    pfn_cuMemAllocHost_v2 cuMemAllocHost;
    pfn_cuMemFreeHost cuMemFreeHost;
    pfn_cuStreamCreate cuStreamCreate;
    pfn_cuStreamDestroy_v2 cuStreamDestroy;
    pfn_cuStreamSynchronize cuStreamSynchronize;
    pfn_cuMemcpyHtoDAsync_v2 cuMemcpyHtoDAsync;
} CudaDriverAPI;

static CudaDriverAPI g_cu = {0};

int anubis_cudrv_init_pool(DoubleBufferPool* pool, size_t buffer_bytes) {
    if (!pool || buffer_bytes == 0) return ANUBIS_ERR_INVALID_ARG;
#ifndef _WIN32
    return ANUBIS_ERR_NO_BACKEND;
#else
    if (!g_cu.loaded) {
        HMODULE h = LoadLibraryA("nvcuda.dll");
        if (!h) return ANUBIS_ERR_NO_BACKEND;

        g_cu.lib = h;
        g_cu.cuInit              = (pfn_cuInit)GetProcAddress(h, "cuInit");
        g_cu.cuDeviceGet         = (pfn_cuDeviceGet)GetProcAddress(h, "cuDeviceGet");
        g_cu.cuCtxCreate         = (pfn_cuCtxCreate_v2)GetProcAddress(h, "cuCtxCreate_v2");
        g_cu.cuCtxDestroy        = (pfn_cuCtxDestroy_v2)GetProcAddress(h, "cuCtxDestroy_v2");
        g_cu.cuCtxSetCurrent     = (pfn_cuCtxSetCurrent)GetProcAddress(h, "cuCtxSetCurrent");
        g_cu.cuMemGetInfo        = (pfn_cuMemGetInfo_v2)GetProcAddress(h, "cuMemGetInfo_v2");
        g_cu.cuMemAlloc          = (pfn_cuMemAlloc_v2)GetProcAddress(h, "cuMemAlloc_v2");
        g_cu.cuMemFree           = (pfn_cuMemFree_v2)GetProcAddress(h, "cuMemFree_v2");
        g_cu.cuMemAllocHost      = (pfn_cuMemAllocHost_v2)GetProcAddress(h, "cuMemAllocHost_v2");
        g_cu.cuMemFreeHost       = (pfn_cuMemFreeHost)GetProcAddress(h, "cuMemFreeHost");
        g_cu.cuStreamCreate      = (pfn_cuStreamCreate)GetProcAddress(h, "cuStreamCreate");
        g_cu.cuStreamDestroy     = (pfn_cuStreamDestroy_v2)GetProcAddress(h, "cuStreamDestroy_v2");
        g_cu.cuStreamSynchronize = (pfn_cuStreamSynchronize)GetProcAddress(h, "cuStreamSynchronize");
        g_cu.cuMemcpyHtoDAsync   = (pfn_cuMemcpyHtoDAsync_v2)GetProcAddress(h, "cuMemcpyHtoDAsync_v2");

        if (!g_cu.cuInit || !g_cu.cuDeviceGet || !g_cu.cuCtxCreate ||
            !g_cu.cuMemAlloc || !g_cu.cuMemAllocHost || !g_cu.cuStreamCreate || !g_cu.cuMemcpyHtoDAsync) {
            FreeLibrary(h);
            memset(&g_cu, 0, sizeof(g_cu));
            return ANUBIS_ERR_NO_BACKEND;
        }

        if (g_cu.cuInit(0) != CUDA_SUCCESS) {
            FreeLibrary(h);
            memset(&g_cu, 0, sizeof(g_cu));
            return ANUBIS_ERR_NO_BACKEND;
        }
        if (g_cu.cuDeviceGet(&g_cu.dev, 0) != CUDA_SUCCESS) {
            FreeLibrary(h);
            memset(&g_cu, 0, sizeof(g_cu));
            return ANUBIS_ERR_NO_BACKEND;
        }
        if (g_cu.cuCtxCreate(&g_cu.ctx, 0, g_cu.dev) != CUDA_SUCCESS) {
            FreeLibrary(h);
            memset(&g_cu, 0, sizeof(g_cu));
            return ANUBIS_ERR_NO_BACKEND;
        }
        g_cu.loaded = 1;
    }

    if (g_cu.cuCtxSetCurrent) g_cu.cuCtxSetCurrent(g_cu.ctx);

    CUdeviceptr devA = 0, devB = 0;
    void* hostPinned = NULL;
    CUstream computeS = NULL, dmaS = NULL;

    if (g_cu.cuMemAlloc(&devA, buffer_bytes) != CUDA_SUCCESS) {
        return ANUBIS_ERR_OOM_VRAM;
    }
    if (g_cu.cuMemAlloc(&devB, buffer_bytes) != CUDA_SUCCESS) {
        g_cu.cuMemFree(devA);
        return ANUBIS_ERR_OOM_VRAM;
    }
    if (g_cu.cuMemAllocHost(&hostPinned, buffer_bytes) != CUDA_SUCCESS) {
        g_cu.cuMemFree(devA);
        g_cu.cuMemFree(devB);
        return ANUBIS_ERR_OOM_RAM;
    }
    memset(hostPinned, 0x2A, buffer_bytes);

    if (g_cu.cuStreamCreate(&computeS, CU_STREAM_NON_BLOCKING) != CUDA_SUCCESS ||
        g_cu.cuStreamCreate(&dmaS, CU_STREAM_NON_BLOCKING) != CUDA_SUCCESS) {
        if (computeS) g_cu.cuStreamDestroy(computeS);
        if (dmaS) g_cu.cuStreamDestroy(dmaS);
        g_cu.cuMemFreeHost(hostPinned);
        g_cu.cuMemFree(devA);
        g_cu.cuMemFree(devB);
        return ANUBIS_ERR_OOM_VRAM;
    }

    pool->vram_buf_a = (uint64_t)devA;
    pool->vram_buf_b = (uint64_t)devB;
    pool->pinned_host_buf = hostPinned;
    pool->buffer_bytes = buffer_bytes;
    pool->active_idx = 0;
    pool->compute_stream = computeS;
    pool->dma_stream = dmaS;
    pool->cuda_enabled = 1;
    return ANUBIS_OK;
#endif
}

int anubis_cudrv_async_dma_transfer(DoubleBufferPool* pool, size_t bytes) {
    if (!g_cu.loaded || !pool || !pool->cuda_enabled) return ANUBIS_ERR_NO_BACKEND;
    if (bytes == 0) return ANUBIS_OK;
    if (bytes > pool->buffer_bytes) bytes = pool->buffer_bytes;

    if (g_cu.cuCtxSetCurrent) g_cu.cuCtxSetCurrent(g_cu.ctx);
    CUdeviceptr dst = (pool->active_idx == 0) ? (CUdeviceptr)pool->vram_buf_b : (CUdeviceptr)pool->vram_buf_a;
    CUstream dmaS = (CUstream)pool->dma_stream;

    if (g_cu.cuMemcpyHtoDAsync(dst, pool->pinned_host_buf, bytes, dmaS) != CUDA_SUCCESS) {
        return ANUBIS_ERR_OOM_VRAM;
    }
    if (g_cu.cuStreamSynchronize(dmaS) != CUDA_SUCCESS) {
        return ANUBIS_ERR_OOM_VRAM;
    }
    pool->active_idx ^= 1;
    return ANUBIS_OK;
}

int anubis_cudrv_mem_info(uint64_t* out_free, uint64_t* out_total) {
    if (!g_cu.loaded || !g_cu.cuMemGetInfo) return ANUBIS_ERR_NO_BACKEND;
    if (g_cu.cuCtxSetCurrent) g_cu.cuCtxSetCurrent(g_cu.ctx);
    size_t f = 0, t = 0;
    if (g_cu.cuMemGetInfo(&f, &t) != CUDA_SUCCESS) return ANUBIS_ERR_NO_BACKEND;
    if (out_free) *out_free = (uint64_t)f;
    if (out_total) *out_total = (uint64_t)t;
    return ANUBIS_OK;
}

void anubis_cudrv_destroy_pool(DoubleBufferPool* pool) {
    if (!g_cu.loaded) return;
    if (g_cu.cuCtxSetCurrent && g_cu.ctx) g_cu.cuCtxSetCurrent(g_cu.ctx);
    if (pool && pool->cuda_enabled) {
        if (pool->compute_stream && g_cu.cuStreamDestroy) g_cu.cuStreamDestroy((CUstream)pool->compute_stream);
        if (pool->dma_stream && g_cu.cuStreamDestroy) g_cu.cuStreamDestroy((CUstream)pool->dma_stream);
        if (pool->vram_buf_a && g_cu.cuMemFree) g_cu.cuMemFree((CUdeviceptr)pool->vram_buf_a);
        if (pool->vram_buf_b && g_cu.cuMemFree) g_cu.cuMemFree((CUdeviceptr)pool->vram_buf_b);
        if (pool->pinned_host_buf && g_cu.cuMemFreeHost) g_cu.cuMemFreeHost(pool->pinned_host_buf);
        pool->vram_buf_a = 0;
        pool->vram_buf_b = 0;
        pool->pinned_host_buf = NULL;
        pool->compute_stream = NULL;
        pool->dma_stream = NULL;
        pool->cuda_enabled = 0;
    }
    if (g_cu.ctx && g_cu.cuCtxDestroy) {
        g_cu.cuCtxDestroy(g_cu.ctx);
        g_cu.ctx = NULL;
    }
#ifdef _WIN32
    if (g_cu.lib) {
        FreeLibrary(g_cu.lib);
        g_cu.lib = NULL;
    }
#endif
    g_cu.loaded = 0;
}
