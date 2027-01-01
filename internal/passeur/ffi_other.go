//go:build !windows

package passeur

import (
	"errors"
	"sync/atomic"
)

type cEngineConfig struct {
	NumLayers          uint32
	NumExpertsPerLayer uint32
	ActiveTopK         uint32
	HiddenDim          uint32
	VRAMBudgetMB       uint32
	CPUThreads         uint32
	UseCUDA            uint32
	DoubleBufferMB     uint32
}

type CoreStats struct {
	TotalTokensDecoded uint64
	HotExpertsCount    uint32
	PinnedExpertsCount uint32
	HotExpertHits      uint64
	ColdExpertCPURuns  uint64
	LastDMABubbleMs    float64
	LastStepMs         float64
	VRAMUsedBytes      uint64
	PinnedRAMBytes     uint64
	CudaVRAMTotalBytes uint64
	CudaVRAMFreeBytes  uint64
	CUDAActive         int32
	AVX2Active         int32
	LlamaActive        int32
	Reserved           int32
	AvgNLL             float64
}

type NativeBridge struct{}

func LoadNativeBridge(dllPath string) (*NativeBridge, error) {
	return nil, errors.New("passeur: pont DLL Windows indisponible sur cet OS (fallback Go actif)")
}

func (b *NativeBridge) Init(cfg cEngineConfig) error { return nil }
func (b *NativeBridge) Shutdown()                    {}
func (b *NativeBridge) SillageRuntimeStats() (uint64, uint64, uint64, bool) {
	return 0, 0, 0, false
}

func (b *NativeBridge) SetLoadMode(mode int32) {}
func (b *NativeBridge) SetMoETune(topK, vramExpLayers int32) {}

func (b *NativeBridge) LoadModel(modelPath, llamaDLLPath string, nGPULayers int32, nCtx, nThreads uint32) error {
	return errors.New("non supporté")
}
func (b *NativeBridge) UnloadModel() error { return nil }
func (b *NativeBridge) Tokenize(text string, maxTokens uint32) ([]int32, error) {
	return nil, errors.New("non supporté")
}
func (b *NativeBridge) TokenToPiece(token int32) (string, error) { return "", nil }
func (b *NativeBridge) IsEOS(token int32) bool                   { return false }
func (b *NativeBridge) KVClear()                                 {}
func (b *NativeBridge) KVTruncate(pos int32) bool                { return false }
func (b *NativeBridge) SetThreads(nThreads, nThreadsBatch uint32) {}
func (b *NativeBridge) SetLoRA(loraPath string, scale float32) error    { return nil }
func (b *NativeBridge) SetSteering(vecPath string, alpha float32) error { return nil }
func (b *NativeBridge) SetGrammar(grammarStr string) error            { return nil }
func (b *NativeBridge) StateSave(path string) error              { return nil }
func (b *NativeBridge) StateLoad(path string) error              { return nil }
func (b *NativeBridge) PrefillChunk(chunkID uint64, tokens []int32, flags uint32, bm25 float32, topK, threads uint32) error {
	return nil
}
func (b *NativeBridge) DecodeStep(inputToken int32, topK, threads uint32, temp, topP float32) (int32, error) {
	return (inputToken + 7) % 32000, nil
}
func (b *NativeBridge) DecodeSpeculative(inputTokens []int32, temp, topP, repeatPenalty float32) ([]int32, error) {
	return []int32{(inputTokens[0] + 7) % 32000}, nil
}
func (b *NativeBridge) Preheat(experts []uint32, vramBudgetMB uint32, cancelFlag *atomic.Int32) (uint32, error) {
	return uint32(len(experts)), nil
}
func (b *NativeBridge) EvictCold(targetFreeBytes uint64, alpha float32) error { return nil }
func (b *NativeBridge) SetVRAMBudget(mb uint32) error                         { return nil }
func (b *NativeBridge) Stats() (CoreStats, error)                             { return CoreStats{}, nil }
