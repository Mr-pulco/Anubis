//go:build windows

package passeur

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"syscall"
	"unsafe"
)

// Structures C miroir strict de native/include/anubis_types.h (Section 7).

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

type cTokenChunk struct {
	ChunkID    uint64
	Tokens     *int32
	TokenCount uint32
	Flags      uint32
	BM25Score  float32
	Reserved   uint32
}

type cPreheatRequest struct {
	ExpertIDs    *uint32
	Count        uint32
	VRAMBudgetMB uint32
	CancelToken  *int32
}

// CoreStats miroir exact de AnubisCoreStats.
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

// NativeBridge encapsule le chargement dynamique de anubis_core.dll via syscall.NewLazyDLL.
type NativeBridge struct {
	dll              *syscall.LazyDLL
	loaded           bool
	procInit         *syscall.LazyProc
	procShutdown     *syscall.LazyProc
	procLoadModel    *syscall.LazyProc
	procSetLoadMode  *syscall.LazyProc
	procSetMoETune   *syscall.LazyProc
	procUnloadModel  *syscall.LazyProc
	procTokenize     *syscall.LazyProc
	procTokenToPiece *syscall.LazyProc
	procIsEOS        *syscall.LazyProc
	procKVClear      *syscall.LazyProc
	procKVTruncate   *syscall.LazyProc
	procSetThreads   *syscall.LazyProc
	procSetLoRA      *syscall.LazyProc
	procSetSteering  *syscall.LazyProc
	procSetGrammar   *syscall.LazyProc
	procStateSave    *syscall.LazyProc
	procStateLoad    *syscall.LazyProc
	procPrefill      *syscall.LazyProc
	procDecodeStep   *syscall.LazyProc
	procDecodeSpec   *syscall.LazyProc
	procPreheat      *syscall.LazyProc
	procEvict        *syscall.LazyProc
	procDecay        *syscall.LazyProc
	procGetStats     *syscall.LazyProc
	procSetVRAM         *syscall.LazyProc
	procSillageStats    *syscall.LazyProc
	procAVX2Dot      *syscall.LazyProc
}

func LoadNativeBridge(dllPath string) (*NativeBridge, error) {
	candidates := []string{}
	if dllPath != "" {
		candidates = append(candidates, dllPath)
	}
	if exe, err := os.Executable(); err == nil {
		exeDir := filepath.Dir(exe)
		candidates = append(candidates, filepath.Join(exeDir, "anubis_core.dll"))
	}
	candidates = append(candidates,
		"anubis_core.dll",
		filepath.Join("native", "anubis_core.dll"),
		filepath.Join("build", "anubis_core.dll"),
	)

	var found string
	for _, c := range candidates {
		if _, err := os.Stat(c); err == nil {
			found = c
			break
		}
	}
	if found == "" {
		return nil, fmt.Errorf("passeur: anubis_core.dll introuvable")
	}

	dll := syscall.NewLazyDLL(found)
	if err := dll.Load(); err != nil {
		return nil, fmt.Errorf("passeur: chargement %s: %w", found, err)
	}

	return &NativeBridge{
		dll:              dll,
		loaded:           true,
		procInit:         dll.NewProc("anubis_init"),
		procShutdown:     dll.NewProc("anubis_shutdown"),
		procLoadModel:    dll.NewProc("anubis_load_model"),
		procSetLoadMode:  dll.NewProc("anubis_llama_set_load_mode"),
		procSetMoETune:   dll.NewProc("anubis_llama_set_moe_tune"),
		procUnloadModel:  dll.NewProc("anubis_unload_model"),
		procTokenize:     dll.NewProc("anubis_tokenize"),
		procTokenToPiece: dll.NewProc("anubis_token_to_piece"),
		procIsEOS:        dll.NewProc("anubis_is_eos"),
		procKVClear:      dll.NewProc("anubis_kv_clear"),
		procKVTruncate:   dll.NewProc("anubis_kv_truncate"),
		procSetThreads:   dll.NewProc("anubis_set_threads"),
		procSetLoRA:      dll.NewProc("anubis_set_lora"),
		procSetSteering:  dll.NewProc("anubis_set_steering"),
		procSetGrammar:   dll.NewProc("anubis_set_grammar"),
		procStateSave:    dll.NewProc("anubis_state_save"),
		procStateLoad:    dll.NewProc("anubis_state_load"),
		procPrefill:      dll.NewProc("anubis_prefill_chunk"),
		procDecodeStep:   dll.NewProc("anubis_decode_step"),
		procDecodeSpec:   dll.NewProc("anubis_decode_speculative"),
		procPreheat:      dll.NewProc("anubis_preheat_experts"),
		procEvict:        dll.NewProc("anubis_evict_cold_experts"),
		procDecay:        dll.NewProc("anubis_decay_frequencies"),
		procGetStats:     dll.NewProc("anubis_get_stats"),
		procSetVRAM:      dll.NewProc("anubis_set_vram_budget"),
		procSillageStats: dll.NewProc("anubis_llama_sillage_stats"),
		procAVX2Dot:      dll.NewProc("anubis_avx2_dot_f32"),
	}, nil
}

func cStringBytes(s string) []byte {
	b := make([]byte, len(s)+1)
	copy(b, s)
	return b
}

func (b *NativeBridge) Init(cfg cEngineConfig) error {
	r, _, _ := b.procInit.Call(uintptr(unsafe.Pointer(&cfg)))
	if int32(r) != 0 {
		return fmt.Errorf("anubis_init erreur ABI %d", int32(r))
	}
	return nil
}

func (b *NativeBridge) Shutdown() {
	if b != nil && b.loaded {
		b.procShutdown.Call()
	}
}

func (b *NativeBridge) SillageRuntimeStats() (decodeCalls, kvBlocks, moeTouches uint64, ok bool) {
	if b == nil || !b.loaded || b.procSillageStats == nil {
		return 0, 0, 0, false
	}
	if err := b.procSillageStats.Find(); err != nil {
		return 0, 0, 0, false
	}
	r, _, _ := b.procSillageStats.Call(
		uintptr(unsafe.Pointer(&decodeCalls)),
		uintptr(unsafe.Pointer(&kvBlocks)),
		uintptr(unsafe.Pointer(&moeTouches)),
	)
	return decodeCalls, kvBlocks, moeTouches, int32(r) != 0
}

func (b *NativeBridge) SetLoadMode(mode int32) {
	if b == nil || !b.loaded || b.procSetLoadMode == nil {
		return
	}
	if err := b.procSetLoadMode.Find(); err == nil {
		_, _, _ = b.procSetLoadMode.Call(uintptr(mode))
	}
}

func (b *NativeBridge) SetMoETune(topK, vramExpLayers int32) {
	if b == nil || !b.loaded || b.procSetMoETune == nil {
		return
	}
	if err := b.procSetMoETune.Find(); err == nil {
		_, _, _ = b.procSetMoETune.Call(uintptr(uint32(topK)), uintptr(uint32(vramExpLayers)))
	}
}

func (b *NativeBridge) LoadModel(modelPath, llamaDLLPath string, nGPULayers int32, nCtx, nThreads uint32) error {
	mp := cStringBytes(modelPath)
	lp := cStringBytes(llamaDLLPath)
	var pinner runtime.Pinner
	pinner.Pin(&mp[0])
	pinner.Pin(&lp[0])
	defer pinner.Unpin()

	r, _, _ := b.procLoadModel.Call(
		uintptr(unsafe.Pointer(&mp[0])),
		uintptr(unsafe.Pointer(&lp[0])),
		uintptr(uint32(nGPULayers)),
		uintptr(nCtx),
		uintptr(nThreads),
	)
	if int32(r) != 0 {
		return fmt.Errorf("anubis_load_model erreur ABI %d", int32(r))
	}
	return nil
}

func (b *NativeBridge) UnloadModel() error {
	if b == nil || b.procUnloadModel == nil {
		return nil
	}
	r, _, _ := b.procUnloadModel.Call()
	if int32(r) != 0 {
		return fmt.Errorf("anubis_unload_model erreur ABI %d", int32(r))
	}
	return nil
}

func (b *NativeBridge) Tokenize(text string, maxTokens uint32) ([]int32, error) {
	if maxTokens == 0 {
		maxTokens = 8192
	}
	tb := cStringBytes(text)
	out := make([]int32, maxTokens)
	var count uint32

	var pinner runtime.Pinner
	pinner.Pin(&tb[0])
	pinner.Pin(&out[0])
	defer pinner.Unpin()

	r, _, _ := b.procTokenize.Call(
		uintptr(unsafe.Pointer(&tb[0])),
		uintptr(unsafe.Pointer(&out[0])),
		uintptr(maxTokens),
		uintptr(unsafe.Pointer(&count)),
	)
	if int32(r) != 0 {
		return nil, fmt.Errorf("anubis_tokenize erreur ABI %d", int32(r))
	}
	return out[:count], nil
}

func (b *NativeBridge) TokenToPiece(token int32) (string, error) {
	buf := make([]byte, 256)
	var outLen int32
	var pinner runtime.Pinner
	pinner.Pin(&buf[0])
	defer pinner.Unpin()

	r, _, _ := b.procTokenToPiece.Call(
		uintptr(uint32(token)),
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(len(buf)),
		uintptr(unsafe.Pointer(&outLen)),
	)
	if int32(r) != 0 {
		return "", fmt.Errorf("anubis_token_to_piece erreur ABI %d", int32(r))
	}
	if outLen <= 0 {
		return "", nil
	}
	return string(buf[:outLen]), nil
}

func (b *NativeBridge) IsEOS(token int32) bool {
	if b == nil || !b.loaded || b.procIsEOS == nil {
		return true
	}
	r, _, _ := b.procIsEOS.Call(uintptr(uint32(token)))
	return int32(r) != 0
}

func (b *NativeBridge) KVClear() {
	if b == nil || !b.loaded || b.procKVClear == nil {
		return
	}
	b.procKVClear.Call()
}

func (b *NativeBridge) KVTruncate(pos int32) bool {
	if b == nil || !b.loaded || b.procKVTruncate == nil {
		return false
	}
	r, _, _ := b.procKVTruncate.Call(uintptr(uint32(pos)))
	return int32(r) == 0
}

func (b *NativeBridge) SetThreads(nThreads, nThreadsBatch uint32) {
	if b != nil && b.loaded && b.procSetThreads != nil {
		b.procSetThreads.Call(uintptr(nThreads), uintptr(nThreadsBatch))
	}
}

func (b *NativeBridge) SetLoRA(loraPath string, scale float32) error {
	if b == nil || !b.loaded || b.procSetLoRA == nil {
		return nil
	}
	pb := cStringBytes(loraPath)
	var pinner runtime.Pinner
	pinner.Pin(&pb[0])
	defer pinner.Unpin()
	scaleMilli := uint32(scale * 1000.0)
	r, _, _ := b.procSetLoRA.Call(uintptr(unsafe.Pointer(&pb[0])), uintptr(scaleMilli))
	if int32(r) != 0 {
		return fmt.Errorf("anubis_set_lora erreur ABI %d", int32(r))
	}
	return nil
}

func (b *NativeBridge) SetSteering(vecPath string, alpha float32) error {
	if b == nil || !b.loaded || b.procSetSteering == nil {
		return nil
	}
	vb := cStringBytes(vecPath)
	var pinner runtime.Pinner
	pinner.Pin(&vb[0])
	defer pinner.Unpin()
	alphaMilli := int32(alpha * 1000.0)
	r, _, _ := b.procSetSteering.Call(uintptr(unsafe.Pointer(&vb[0])), uintptr(uint32(alphaMilli)))
	if int32(r) != 0 {
		return fmt.Errorf("anubis_set_steering erreur ABI %d", int32(r))
	}
	return nil
}

func (b *NativeBridge) SetGrammar(grammarStr string) error {
	if b == nil || !b.loaded || b.procSetGrammar == nil {
		return nil
	}
	gb := cStringBytes(grammarStr)
	var pinner runtime.Pinner
	pinner.Pin(&gb[0])
	defer pinner.Unpin()
	r, _, _ := b.procSetGrammar.Call(uintptr(unsafe.Pointer(&gb[0])))
	if int32(r) != 0 {
		return fmt.Errorf("anubis_set_grammar erreur ABI %d", int32(r))
	}
	return nil
}

func (b *NativeBridge) StateSave(path string) error {
	pb := cStringBytes(path)
	var pinner runtime.Pinner
	pinner.Pin(&pb[0])
	defer pinner.Unpin()
	r, _, _ := b.procStateSave.Call(uintptr(unsafe.Pointer(&pb[0])))
	if int32(r) != 0 {
		return fmt.Errorf("anubis_state_save erreur ABI %d", int32(r))
	}
	return nil
}

func (b *NativeBridge) StateLoad(path string) error {
	pb := cStringBytes(path)
	var pinner runtime.Pinner
	pinner.Pin(&pb[0])
	defer pinner.Unpin()
	r, _, _ := b.procStateLoad.Call(uintptr(unsafe.Pointer(&pb[0])))
	if int32(r) != 0 {
		return fmt.Errorf("anubis_state_load erreur ABI %d", int32(r))
	}
	return nil
}

func (b *NativeBridge) PrefillChunk(chunkID uint64, tokens []int32, flags uint32, bm25 float32, topK, threads uint32) error {
	if len(tokens) == 0 {
		return nil
	}
	var pinner runtime.Pinner
	pinner.Pin(&tokens[0])
	defer pinner.Unpin()

	cc := cTokenChunk{
		ChunkID:    chunkID,
		Tokens:     &tokens[0],
		TokenCount: uint32(len(tokens)),
		Flags:      flags,
		BM25Score:  bm25,
	}
	r, _, _ := b.procPrefill.Call(
		uintptr(unsafe.Pointer(&cc)),
		uintptr(topK),
		uintptr(threads),
	)
	if int32(r) != 0 {
		return fmt.Errorf("anubis_prefill_chunk erreur ABI %d", int32(r))
	}
	return nil
}

func (b *NativeBridge) DecodeStep(inputToken int32, topK, threads uint32, temp, topP float32) (int32, error) {
	var outToken int32
	tempMilli := uint32(temp * 1000.0)
	topPMilli := uint32(topP * 1000.0)
	r, _, _ := b.procDecodeStep.Call(
		uintptr(uint32(inputToken)),
		uintptr(topK),
		uintptr(threads),
		uintptr(tempMilli),
		uintptr(topPMilli),
		uintptr(unsafe.Pointer(&outToken)),
	)
	if int32(r) != 0 {
		return 0, fmt.Errorf("anubis_decode_step erreur ABI %d", int32(r))
	}
	return outToken, nil
}

func (b *NativeBridge) DecodeSpeculative(inputTokens []int32, temp, topP, repeatPenalty float32) ([]int32, error) {
	if len(inputTokens) == 0 {
		return nil, nil
	}
	outCap := len(inputTokens)
	if outCap < 8 {
		outCap = 8 // Supporte jusqu'à 6+ tokens acceptés en 1 passe (MTP + ngram-mod)
	}
	out := make([]int32, outCap)
	var accepted uint32
	tempMilli := uint32(temp * 1000.0)
	topPMilli := uint32(topP * 1000.0)
	repMilli := uint32(repeatPenalty * 1000.0)

	var pinner runtime.Pinner
	pinner.Pin(&inputTokens[0])
	pinner.Pin(&out[0])
	defer pinner.Unpin()

	r, _, _ := b.procDecodeSpec.Call(
		uintptr(unsafe.Pointer(&inputTokens[0])),
		uintptr(len(inputTokens)),
		uintptr(tempMilli),
		uintptr(topPMilli),
		uintptr(repMilli),
		uintptr(unsafe.Pointer(&out[0])),
		uintptr(unsafe.Pointer(&accepted)),
	)
	if int32(r) != 0 {
		return nil, fmt.Errorf("anubis_decode_speculative erreur ABI %d", int32(r))
	}
	if int(accepted) > len(out) {
		accepted = uint32(len(out))
	}
	return out[:accepted], nil
}

func (b *NativeBridge) Preheat(experts []uint32, vramBudgetMB uint32, cancelFlag *atomic.Int32) (uint32, error) {
	var pinner runtime.Pinner
	var expPtr *uint32
	if len(experts) > 0 {
		pinner.Pin(&experts[0])
		expPtr = &experts[0]
	}
	var cancelVal int32
	if cancelFlag != nil {
		cancelVal = cancelFlag.Load()
	}
	pinner.Pin(&cancelVal)
	defer pinner.Unpin()

	req := cPreheatRequest{
		ExpertIDs:    expPtr,
		Count:        uint32(len(experts)),
		VRAMBudgetMB: vramBudgetMB,
		CancelToken:  &cancelVal,
	}
	var promoted uint32
	r, _, _ := b.procPreheat.Call(
		uintptr(unsafe.Pointer(&req)),
		uintptr(unsafe.Pointer(&promoted)),
	)
	if int32(r) != 0 {
		return promoted, fmt.Errorf("anubis_preheat_experts erreur ABI %d", int32(r))
	}
	return promoted, nil
}

func (b *NativeBridge) EvictCold(targetFreeBytes uint64, alpha float32) error {
	alphaMilli := uint32(alpha * 1000.0)
	r, _, _ := b.procEvict.Call(uintptr(targetFreeBytes), uintptr(alphaMilli))
	if int32(r) != 0 {
		return fmt.Errorf("anubis_evict_cold_experts erreur ABI %d", int32(r))
	}
	return nil
}

func (b *NativeBridge) SetVRAMBudget(mb uint32) error {
	r, _, _ := b.procSetVRAM.Call(uintptr(mb))
	if int32(r) != 0 {
		return fmt.Errorf("anubis_set_vram_budget erreur ABI %d", int32(r))
	}
	return nil
}

func (b *NativeBridge) Stats() (CoreStats, error) {
	var st CoreStats
	r, _, _ := b.procGetStats.Call(uintptr(unsafe.Pointer(&st)))
	if int32(r) != 0 {
		return st, fmt.Errorf("anubis_get_stats erreur ABI %d", int32(r))
	}
	return st, nil
}
