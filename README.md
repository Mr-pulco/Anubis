# Anubis

> *« Celui qui pèse ce qui reste et ce qui part. »*

Moteur d'inférence hybride CPU/GPU à faible VRAM écrit en **Go** + cœur natif **C/AVX2 + Driver CUDA (`nvcuda.dll`) + pont dynamique `llama.dll`**.

## Architecture (4 couches)
1. **Serveur HTTP OpenAI-compat** (`internal/server`) : `/v1/chat/completions` (SSE), `/v1/models`, `/v1/presets/activate`, `/v1/experts/preheat`, `/v1/telemetry/stream`, `/metrics`, `/ui` (embarquée via `//go:embed`).
2. **La Balance** (`internal/balance`) : compacteur BM25 sur `[]int32`, archives froides alignées 4 096 octets (`ANUBIS01`), réinjection double passe, indexation asynchrone et *Prompt Lookup Decoding*.
3. **L'Embaumement** (`internal/embaumement`) : cache binaire KV/GDN (`*.kvbin`), *Copy-on-Write* (`ForkBranch`) et *Decaying Precision KV*.
4. **Le Passeur** (`internal/passeur`, `native/`) : exécuteur hybride AVX2/FMA + double buffering VRAM/Pinned RAM via `nvcuda.dll` (`cuMemAlloc_v2`, `cuMemAllocHost_v2`, `cuMemcpyHtoDAsync_v2`), éviction hybride LRU/LFU et pont dynamique `llama.dll` pour `.gguf`.
5. **Memory Reclaimer & Gouvernance** (`internal/reclaimer`, `internal/presets`, `internal/telemetry`, `internal/bench`) : `EmptyWorkingSet`, EcoQoS, `VirtualLock`, restauration automatique à l'arrêt, sondes thermiques et suite de non-régression `anubis bench`.

## Build (Windows 11 — Go + GCC/MSYS2)

```powershell
# 1. Compiler le cœur natif C/AVX2 + Driver CUDA + pont llama.dll
gcc -O3 -mavx2 -mfma -shared -DANUBIS_BUILD_DLL native/src/anubis_core.c native/src/anubis_cuda_driver.c native/src/anubis_llama_bridge.c -o anubis_core.dll

# 2. Compiler le binaire Go
go build -trimpath -ldflags="-s -w" -o anubis.exe ./cmd/anubis

# 3. Tests & benchmark
go test -v ./...
.\anubis.exe bench --suite standard
```

## Démarrage avec un modèle `.gguf`

Déposer `llama.dll`, `ggml*.dll` et le runtime CUDA (`cudart64_12.dll`, `cublas64_12.dll`, `cublasLt64_12.dll`, `libomp.dll`) d'une release Windows CUDA `llama.cpp` à côté d'`anubis.exe`, puis :

```powershell
.\anubis.exe serve --model C:\chemin\vers\modele.gguf --llama-dll .\llama.dll --n-gpu-layers 24 --enable-ui --enable-presets --enable-preheat
```
