package sillage

import "math/bits"

// SparseArray stocke des uint32 en omettant tous les zéros.
// Organisation SoA pure : zéro octet de padding entre Mask et Offset.
type SparseArray struct {
	Length  int
	Masks   []uint64 // Bit i à 1 si l'élément local i est non nul
	Offsets []uint32 // Index de départ de chaque zone dans Values
	Values  []uint32 // Flux compacté des valeurs non nulles
}

// Encode compresse un tableau brut en structure Sillage SoA.
func Encode(src []uint32) SparseArray {
	n := len(src)
	numZones := (n + 63) >> 6
	masks := make([]uint64, numZones)
	offsets := make([]uint32, numZones)
	values := make([]uint32, 0, n/4)

	for z := 0; z < numZones; z++ {
		offsets[z] = uint32(len(values))
		var mask uint64

		base := z << 6
		limit := min(base+64, n)
		for i := base; i < limit; i++ {
			if src[i] != 0 {
				mask |= 1 << (i - base)
				values = append(values, src[i])
			}
		}
		masks[z] = mask
	}

	return SparseArray{
		Length:  n,
		Masks:   masks,
		Offsets: offsets,
		Values:  values,
	}
}

// Get lit l'élément à l'index idx en temps constant O(1) via POPCNT.
func (sa *SparseArray) Get(idx int) uint32 {
	if idx < 0 || idx >= sa.Length {
		return 0
	}
	z := idx >> 6
	local := uint(idx & 63)
	mask := sa.Masks[z]
	if (mask>>local)&1 == 0 {
		return 0
	}
	beforeMask := mask & ((uint64(1) << local) - 1)
	rank := uint32(bits.OnesCount64(beforeMask))
	return sa.Values[sa.Offsets[z]+rank]
}

// DecodeZone déplie une zone complète de 64 éléments dans dst (streaming/batch).
// Intègre le trim de bloc vide (mask == 0) et le trim logique à la volée [start, end).
func (sa *SparseArray) DecodeZone(z int, dst *[64]uint32) {
	clear(dst[:])
	if z < 0 || z >= len(sa.Masks) {
		return
	}
	mask := sa.Masks[z]
	if mask == 0 {
		return
	}

	start := bits.TrailingZeros64(mask)
	end := 64 - bits.LeadingZeros64(mask)

	offset := sa.Offsets[z]
	sub := mask >> start

	for i := start; i < end; i++ {
		if sub&1 != 0 {
			dst[i] = sa.Values[offset]
			offset++
		}
		sub >>= 1
	}
}
