package passeur

import (
	"encoding/binary"
	"math"
)

// Codes ggml_type officiels pour les 9 I-Quants asymétriques (FerrousLLM / llama.cpp).
const (
	GGMLTypeIQ2XXS uint32 = 16
	GGMLTypeIQ2XS  uint32 = 17
	GGMLTypeIQ3XXS uint32 = 18
	GGMLTypeIQ1S   uint32 = 19
	GGMLTypeIQ4NL  uint32 = 20
	GGMLTypeIQ3S   uint32 = 21
	GGMLTypeIQ2S   uint32 = 22
	GGMLTypeIQ4XS  uint32 = 23
	GGMLTypeIQ1M   uint32 = 29
)

// IQuantSpec décrit la géométrie d'un format de quantification asymétrique I-Quant.
type IQuantSpec struct {
	TypeID        uint32
	Name          string
	BlockSize     uint64
	TypeSize      uint64
	BitsPerWeight float64
}

var iquantTable = map[uint32]IQuantSpec{
	GGMLTypeIQ2XXS: {TypeID: GGMLTypeIQ2XXS, Name: "IQ2_XXS", BlockSize: 256, TypeSize: 66, BitsPerWeight: 2.06},
	GGMLTypeIQ2XS:  {TypeID: GGMLTypeIQ2XS, Name: "IQ2_XS", BlockSize: 256, TypeSize: 74, BitsPerWeight: 2.31},
	GGMLTypeIQ3XXS: {TypeID: GGMLTypeIQ3XXS, Name: "IQ3_XXS", BlockSize: 256, TypeSize: 98, BitsPerWeight: 3.06},
	GGMLTypeIQ1S:   {TypeID: GGMLTypeIQ1S, Name: "IQ1_S", BlockSize: 256, TypeSize: 50, BitsPerWeight: 1.56},
	GGMLTypeIQ4NL:  {TypeID: GGMLTypeIQ4NL, Name: "IQ4_NL", BlockSize: 32, TypeSize: 18, BitsPerWeight: 4.50},
	GGMLTypeIQ3S:   {TypeID: GGMLTypeIQ3S, Name: "IQ3_S", BlockSize: 256, TypeSize: 110, BitsPerWeight: 3.44},
	GGMLTypeIQ2S:   {TypeID: GGMLTypeIQ2S, Name: "IQ2_S", BlockSize: 256, TypeSize: 82, BitsPerWeight: 2.56},
	GGMLTypeIQ4XS:  {TypeID: GGMLTypeIQ4XS, Name: "IQ4_XS", BlockSize: 256, TypeSize: 136, BitsPerWeight: 4.25},
	GGMLTypeIQ1M:   {TypeID: GGMLTypeIQ1M, Name: "IQ1_M", BlockSize: 256, TypeSize: 56, BitsPerWeight: 1.75},
}

// LookupIQuant retourne la spécification d'un des 9 formats I-Quant s'il est reconnu.
func LookupIQuant(ggmlType uint32) (IQuantSpec, bool) {
	spec, ok := iquantTable[ggmlType]
	return spec, ok
}

// IsIQuant indique si ggmlType correspond à un des 9 I-Quants asymétriques.
func IsIQuant(ggmlType uint32) bool {
	_, ok := iquantTable[ggmlType]
	return ok
}

// IQuantTensorBytes calcule la taille exacte en octets d'un tenseur I-Quant de nElements.
func IQuantTensorBytes(ggmlType uint32, nElements uint64) (uint64, bool) {
	spec, ok := iquantTable[ggmlType]
	if !ok || spec.BlockSize == 0 {
		return 0, false
	}
	blocks := (nElements + spec.BlockSize - 1) / spec.BlockSize
	return blocks * spec.TypeSize, true
}

// Table non-linéaire kvalues_iq4nl officielle (llama.cpp / FerrousLLM).
var kvaluesIQ4NL = [16]int8{
	-127, -104, -83, -65, -49, -35, -22, -10,
	1, 13, 25, 38, 53, 69, 89, 113,
}

// fp16BitsToF32 convertit un IEEE-754 float16 en bits float32 sans allocation.
func fp16BitsToF32(h uint16) uint32 {
	sign := uint32(h>>15) << 31
	exp := uint32((h >> 10) & 0x1F)
	mant := uint32(h & 0x3FF)
	switch exp {
	case 0:
		if mant == 0 {
			return sign
		}
		exp = 127 - 14
		for (mant & 0x400) == 0 {
			mant <<= 1
			exp--
		}
		mant &= 0x3FF
		return sign | (exp << 23) | (mant << 13)
	case 31:
		return sign | 0x7F800000 | (mant << 13)
	default:
		return sign | ((exp + (127 - 15)) << 23) | (mant << 13)
	}
}

// DequantIQ4NL déquantifie nBlocks blocs IQ4_NL (18 octets -> 32 float32 chacun).
func DequantIQ4NL(src []byte, dst []float32, nBlocks int) {
	for b := 0; b < nBlocks; b++ {
		blk := src[b*18 : (b+1)*18]
		d := math.Float32frombits(fp16BitsToF32(binary.LittleEndian.Uint16(blk[0:2])))
		qs := blk[2:18]
		out := dst[b*32 : (b+1)*32]
		for j := 0; j < 16; j++ {
			q := qs[j]
			out[j] = d * float32(kvaluesIQ4NL[q&0x0F])
			out[j+16] = d * float32(kvaluesIQ4NL[q>>4])
		}
	}
}

// DequantIQ4XS déquantifie nBlocks super-blocs IQ4_XS (136 octets -> 256 float32 chacun).
func DequantIQ4XS(src []byte, dst []float32, nBlocks int) {
	for b := 0; b < nBlocks; b++ {
		blk := src[b*136 : (b+1)*136]
		d := math.Float32frombits(fp16BitsToF32(binary.LittleEndian.Uint16(blk[0:2])))
		scalesH := binary.LittleEndian.Uint16(blk[2:4])
		scalesL := blk[4:8]
		qs := blk[8:136]
		out := dst[b*256 : (b+1)*256]

		for ib := 0; ib < 8; ib++ {
			lo4 := (scalesL[ib/2] >> uint((ib%2)*4)) & 0x0F
			hi2 := uint8((scalesH >> uint(2*ib)) & 0x03)
			ls := int(lo4|(hi2<<4)) - 32
			dl := d * float32(ls)
			subQ := qs[ib*16 : (ib+1)*16]
			subOut := out[ib*32 : (ib+1)*32]
			for j := 0; j < 16; j++ {
				q := subQ[j]
				subOut[j] = dl * float32(kvaluesIQ4NL[q&0x0F])
				subOut[j+16] = dl * float32(kvaluesIQ4NL[q>>4])
			}
		}
	}
}
