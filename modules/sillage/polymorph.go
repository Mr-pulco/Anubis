package sillage

import "math/bits"

// PolyArray implémente l'encodage polymorphe (tag 2 bits par zone de 64 éléments).
// Chaque octet de Tags couvre 4 zones : Empty(00), Sparse(01), Raw(10), Run(11).
type PolyArray struct {
	Length  int
	Tags    []uint8  // 2 bits par zone (4 zones par octet)
	Masks   []uint64 // Utilisé en mode Sparse uniquement
	Offsets []uint32 // Index de départ dans Values pour chaque zone
	Values  []uint32 // Flux compacté des valeurs
}

func (pa *PolyArray) zoneTag(z int) uint8 {
	return (pa.Tags[z>>2] >> uint((z&3)*2)) & 0x3
}

func setZoneTag(tags []uint8, z int, mode uint8) {
	shift := uint((z & 3) * 2)
	tags[z>>2] = (tags[z>>2] &^ (0x3 << shift)) | ((mode & 0x3) << shift)
}

// EncodePoly choisit automatiquement par zone le mode le plus économique en bande passante :
// Empty (0 elem), Run (1 elem), Sparse (< 48 non-nuls), ou Raw (64 elems).
func EncodePoly(src []uint32) PolyArray {
	n := len(src)
	numZones := (n + 63) >> 6
	tags := make([]uint8, (numZones+3)>>2)
	masks := make([]uint64, numZones)
	offsets := make([]uint32, numZones)
	values := make([]uint32, 0, n/2)

	for z := 0; z < numZones; z++ {
		offsets[z] = uint32(len(values))
		base := z << 6
		limit := min(base+64, n)
		zoneLen := limit - base

		var mask uint64
		nonZero := 0
		firstVal := src[base]
		allEqual := (zoneLen == 64)

		for i := 0; i < zoneLen; i++ {
			v := src[base+i]
			if v != firstVal {
				allEqual = false
			}
			if v != 0 {
				mask |= 1 << uint(i)
				nonZero++
			}
		}

		switch {
		case nonZero == 0:
			setZoneTag(tags, z, ModeEmpty)
		case allEqual:
			setZoneTag(tags, z, ModeRun)
			values = append(values, firstVal)
		case zoneLen == 64 && nonZero >= 48:
			// Au-delà de ~75% de densité, Raw évite les popcnt et le masque.
			setZoneTag(tags, z, ModeRaw)
			values = append(values, src[base:limit]...)
		default:
			setZoneTag(tags, z, ModeSparse)
			masks[z] = mask
			for i := 0; i < zoneLen; i++ {
				if (mask>>uint(i))&1 != 0 {
					values = append(values, src[base+i])
				}
			}
		}
	}

	return PolyArray{
		Length:  n,
		Tags:    tags,
		Masks:   masks,
		Offsets: offsets,
		Values:  values,
	}
}

// Get lit l'élément idx en O(1) selon le tag polymorphe de sa zone.
func (pa *PolyArray) Get(idx int) uint32 {
	if idx < 0 || idx >= pa.Length {
		return 0
	}
	z := idx >> 6
	local := uint(idx & 63)
	switch pa.zoneTag(z) {
	case ModeEmpty:
		return 0
	case ModeRun:
		return pa.Values[pa.Offsets[z]]
	case ModeRaw:
		return pa.Values[pa.Offsets[z]+uint32(local)]
	default: // ModeSparse
		mask := pa.Masks[z]
		if (mask>>local)&1 == 0 {
			return 0
		}
		rank := uint32(bits.OnesCount64(mask & ((uint64(1) << local) - 1)))
		return pa.Values[pa.Offsets[z]+rank]
	}
}

// DecodeZone déplie une zone de 64 éléments dans dst en adaptant le chemin au tag.
func (pa *PolyArray) DecodeZone(z int, dst *[64]uint32) {
	if z < 0 || z >= len(pa.Offsets) {
		clear(dst[:])
		return
	}
	off := pa.Offsets[z]
	switch pa.zoneTag(z) {
	case ModeEmpty:
		clear(dst[:])
	case ModeRun:
		v := pa.Values[off]
		for i := 0; i < 64; i++ {
			dst[i] = v
		}
	case ModeRaw:
		copy(dst[:], pa.Values[off:off+64])
	default: // ModeSparse
		clear(dst[:])
		mask := pa.Masks[z]
		if mask == 0 {
			return
		}
		start := bits.TrailingZeros64(mask)
		end := 64 - bits.LeadingZeros64(mask)
		sub := mask >> start
		for i := start; i < end; i++ {
			if sub&1 != 0 {
				dst[i] = pa.Values[off]
				off++
			}
			sub >>= 1
		}
	}
}
