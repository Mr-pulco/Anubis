package passeur

import (
	"fmt"
	"path/filepath"
	"runtime"
)

// HardwareSpec décrit les ressources matérielles détectées pour la calibration.
type HardwareSpec struct {
	LogicalCPUs  int     `json:"logical_cpus"`
	PhysicalCPUs int     `json:"physical_cpus"`
	AvailRAMMB   uint64  `json:"avail_ram_mb"`
	VRAMTotalMB  float64 `json:"vram_total_mb"`
	VRAMUsedMB   float64 `json:"vram_used_mb"`
	VRAMFreeMB   float64 `json:"vram_free_mb"`
}

// AutoCalibration contient les paramètres recommandés pour un couple (matériel, GGUF).
type AutoCalibration struct {
	Hardware           HardwareSpec `json:"hardware"`
	ModelName          string       `json:"model_name"`
	ModelSizeGB        float64      `json:"model_size_gb"`
	Architecture       string       `json:"architecture"`
	NumLayers          uint32       `json:"num_layers"`
	NumExperts         uint32       `json:"num_experts"`
	RecommendedThreads uint32       `json:"recommended_threads"`
	RecommendedGPULay  int32        `json:"recommended_gpu_layers"`
	RecommendedCtx     uint32       `json:"recommended_ctx"`
	RecommendedVRAMMB  uint32       `json:"recommended_vram_mb"`
	RecommendedDirect  bool         `json:"recommended_direct_io"`
	Summary            string       `json:"summary"`
}

// DetectHardwareSpec collecte CPU, RAM libre et VRAM GPU disponible.
func DetectHardwareSpec(vramTotalMB, vramUsedMB float64) HardwareSpec {
	logCPUs := runtime.NumCPU()
	phys := logCPUs / 2
	if phys < 2 {
		phys = logCPUs
	}
	if phys < 1 {
		phys = 1
	}
	availRAM := AvailableRAMBytes() / (1024 * 1024)
	if vramTotalMB <= 0 {
		vramTotalMB = 4096
	}
	vramFree := vramTotalMB - vramUsedMB
	if vramFree < 0 {
		vramFree = 0
	}
	return HardwareSpec{
		LogicalCPUs:  logCPUs,
		PhysicalCPUs: phys,
		AvailRAMMB:   availRAM,
		VRAMTotalMB:  vramTotalMB,
		VRAMUsedMB:   vramUsedMB,
		VRAMFreeMB:   vramFree,
	}
}

// ComputeAutoCalibration calcule les réglages optimaux pour un GGUF donné sur le matériel courant.
func ComputeAutoCalibration(modelPath string, vramTotalMB, vramUsedMB float64) AutoCalibration {
	hw := DetectHardwareSpec(vramTotalMB, vramUsedMB)
	totalBytes := TotalGGUFSizeBytes(modelPath)
	sizeGB := float64(totalBytes) / (1024 * 1024 * 1024)
	modelMB := float64(totalBytes) / (1024 * 1024)

	arch := "llama"
	layers := uint32(40)
	experts := uint32(0)
	if info, err := InspectGGUF(modelPath); err == nil {
		if info.Architecture != "" {
			arch = info.Architecture
		}
		if info.NumLayers > 0 {
			layers = info.NumLayers
		}
		experts = info.NumExperts
	}

	// Threads : cœurs physiques - 1 (laisse 1 cœur pour OS/UI/GPU feeder), borné [2, 16]
	threads := uint32(hw.PhysicalCPUs)
	if threads > 4 {
		threads--
	}
	if threads < 2 {
		threads = 2
	}
	if threads > 16 {
		threads = 16
	}

	// Marge OS/affichage VRAM : 450 Mo
	usableVRAM := hw.VRAMFreeMB - 450
	if usableVRAM < 512 {
		usableVRAM = hw.VRAMTotalMB * 0.72
	}

	var gpuLayers int32
	if modelMB > 0 && modelMB <= usableVRAM {
		gpuLayers = -1 // Modèle 100% en VRAM
	} else if modelMB > 0 && layers > 0 {
		perLayerMB := modelMB / float64(layers)
		est := int32((usableVRAM * 0.85) / perLayerMB)
		if est < 0 {
			est = 0
		}
		if uint32(est) >= layers {
			gpuLayers = -1
		} else {
			gpuLayers = est
		}
	} else {
		gpuLayers = -1
	}

	// DirectIO désactivé par défaut (mmap/LLAMA_LOAD_MODE_NONE est requis pour la stabilité multi-shard Windows)
	useDirect := false

	// Contexte max : si le modèle déborde la VRAM (MoE hybride), garder 12288 max pour éviter le spill KV en RAM partagée
	var ctxSize uint32 = 12288
	if modelMB > 0 && modelMB <= usableVRAM && hw.AvailRAMMB >= 8192 {
		ctxSize = 32768
	} else if hw.AvailRAMMB < 10240 {
		ctxSize = 8192
	}

	// Budget VRAM dédié au cache d'experts MoE : laisser la priorité VRAM aux couches denses + KV cache llama.dll
	vramBudget := uint32(usableVRAM * 0.38)
	if modelMB > usableVRAM && vramBudget > 1400 {
		vramBudget = 1400
	} else if experts == 0 && modelMB <= usableVRAM {
		vramBudget = uint32(usableVRAM * 0.80)
	}
	if vramBudget < 512 {
		vramBudget = 512
	}
	if float64(vramBudget) > hw.VRAMTotalMB-600 && hw.VRAMTotalMB > 1200 {
		vramBudget = uint32(hw.VRAMTotalMB - 600)
	}

	name := filepath.Base(modelPath)
	if name == "." || name == "" {
		name = "aucun"
	}
	layLabel := fmt.Sprintf("%d couches GPU", gpuLayers)
	if gpuLayers < 0 {
		layLabel = "100% GPU (-1)"
	}
	summary := fmt.Sprintf("%s (%.1f Go, %s) · %d threads · %s · ctx=%d · VRAM_exp=%dM · DirectIO=%v",
		name, sizeGB, arch, threads, layLabel, ctxSize, vramBudget, useDirect)

	return AutoCalibration{
		Hardware:           hw,
		ModelName:          name,
		ModelSizeGB:        sizeGB,
		Architecture:       arch,
		NumLayers:          layers,
		NumExperts:         experts,
		RecommendedThreads: threads,
		RecommendedGPULay:  gpuLayers,
		RecommendedCtx:     ctxSize,
		RecommendedVRAMMB:  vramBudget,
		RecommendedDirect:  useDirect,
		Summary:            summary,
	}
}
