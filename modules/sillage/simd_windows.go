//go:build windows

package sillage

import (
	"syscall"
	"unsafe"
)

// SIMDKernel charge sillage.dll pour exécuter les noyaux AVX2/BMI2 natifs.
type SIMDKernel struct {
	dll        *syscall.LazyDLL
	decodeU32  *syscall.LazyProc
	pack4      *syscall.LazyProc
	unpack4    *syscall.LazyProc
	loaded     bool
}

// LoadSIMD charge sillage.dll (retourne nil si absente, fallback Go pur reste utilisable).
func LoadSIMD(dllPath string) *SIMDKernel {
	if dllPath == "" {
		dllPath = "sillage.dll"
	}
	dll := syscall.NewLazyDLL(dllPath)
	if err := dll.Load(); err != nil {
		return nil
	}
	return &SIMDKernel{
		dll:       dll,
		decodeU32: dll.NewProc("sillage_decode_zone_sparse_u32"),
		pack4:     dll.NewProc("sillage_pack4_64"),
		unpack4:   dll.NewProc("sillage_unpack4_64"),
		loaded:    true,
	}
}

// DecodeZoneSparse appelle sillage_decode_zone_sparse_u32 en C/AVX2.
func (sk *SIMDKernel) DecodeZoneSparse(mask uint64, values []uint32, dst *[64]uint32) {
	if sk == nil || !sk.loaded {
		return
	}
	var vPtr uintptr
	if len(values) > 0 {
		vPtr = uintptr(unsafe.Pointer(&values[0]))
	}
	_, _, _ = sk.decodeU32.Call(uintptr(mask), vPtr, uintptr(unsafe.Pointer(&dst[0])))
}

// Pack4 compresse 64 uint32 [0..15] dans 32 octets.
func (sk *SIMDKernel) Pack4(src *[64]uint32, dst *[32]uint8) {
	if sk == nil || !sk.loaded {
		return
	}
	_, _, _ = sk.pack4.Call(uintptr(unsafe.Pointer(&src[0])), uintptr(unsafe.Pointer(&dst[0])))
}

// Unpack4 déplie 32 octets vers 64 uint32 en AVX2.
func (sk *SIMDKernel) Unpack4(src *[32]uint8, dst *[64]uint32) {
	if sk == nil || !sk.loaded {
		return
	}
	_, _, _ = sk.unpack4.Call(uintptr(unsafe.Pointer(&src[0])), uintptr(unsafe.Pointer(&dst[0])))
}
