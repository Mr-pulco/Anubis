//go:build !windows

package sillage

type SIMDKernel struct{}

func LoadSIMD(string) *SIMDKernel                                 { return nil }
func (sk *SIMDKernel) DecodeZoneSparse(uint64, []uint32, *[64]uint32) {}
func (sk *SIMDKernel) Pack4(*[64]uint32, *[32]uint8)              {}
func (sk *SIMDKernel) Unpack4(*[32]uint8, *[64]uint32)            {}
