//go:build !windows

package passeur

import "os"

func AvailableRAMBytes() uint64 { return 0 }

func TotalGGUFSizeBytes(modelPath string) int64 {
	st, err := os.Stat(modelPath)
	if err != nil {
		return 0
	}
	return st.Size()
}

func ShouldUseDirectIO(modelPath string, forceDirectIO bool) (bool, int64, uint64) {
	return forceDirectIO, TotalGGUFSizeBytes(modelPath), 0
}
