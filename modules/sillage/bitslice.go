package sillage

// XorDeltaEncode transforme des valeurs consécutives par XOR différentiel :
// les bits identiques s'annulent et deviennent des zéros exploitables par Sillage.
func XorDeltaEncode(src, dst []uint32) {
	if len(src) == 0 || len(dst) < len(src) {
		return
	}
	var prev uint32
	for i, v := range src {
		dst[i] = v ^ prev
		prev = v
	}
}

// XorDeltaDecode reconstruit le flux original dans l'ALU sans branchement.
func XorDeltaDecode(src, dst []uint32) {
	if len(src) == 0 || len(dst) < len(src) {
		return
	}
	var prev uint32
	for i, d := range src {
		v := d ^ prev
		dst[i] = v
		prev = v
	}
}

// SplitMSB16LSB16 découpe un bloc de valeurs 32 bits en deux plans :
// - msb : 16 bits de poids fort (pour filtrage / attention rapide)
// - lsb : 16 bits de poids faible (lus uniquement si le masque d'attention l'exige)
func SplitMSB16LSB16(src []uint32, msb, lsb []uint16) {
	n := min(len(src), min(len(msb), len(lsb)))
	for i := 0; i < n; i++ {
		v := src[i]
		msb[i] = uint16(v >> 16)
		lsb[i] = uint16(v & 0xFFFF)
	}
}

// ReconstructMSB16LSB16 réassemble les 32 bits pour les indices activés dans mask64.
func ReconstructMSB16LSB16(msb, lsb []uint16, mask64 uint64, dst []uint32) {
	n := min(len(msb), min(len(lsb), min(len(dst), 64)))
	for i := 0; i < n; i++ {
		v := uint32(msb[i]) << 16
		if (mask64>>uint(i))&1 != 0 {
			v |= uint32(lsb[i])
		}
		dst[i] = v
	}
}

// BitSlice32 pivote 64 entiers uint32 à 90° en 32 plans de bits (du LSB bit 0 au MSB bit 31).
// Un plan nul (= 0) permet de supprimer en bloc un plan vide sans lecture RAM.
type BitSlice32 struct {
	Planes   [32]uint64 // Planes[b] contient le bit b des 64 éléments
	NonEmpty uint32     // Masque des plans non nuls (bit b = 1 si Planes[b] != 0)
}

// EncodeBitSlice32 encode jusqu'à 64 uint32 en 32 plans de bits transposés.
func EncodeBitSlice32(src []uint32) BitSlice32 {
	var bs BitSlice32
	n := min(len(src), 64)
	for i := 0; i < n; i++ {
		v := src[i]
		bitPos := uint64(1) << uint(i)
		for v != 0 {
			b := trailingZeros32(v)
			bs.Planes[b] |= bitPos
			v &= v - 1
		}
	}
	for b := 0; b < 32; b++ {
		if bs.Planes[b] != 0 {
			bs.NonEmpty |= uint32(1) << uint(b)
		}
	}
	return bs
}

// DecodeProgressive reconstruit les 64 valeurs en ne lisant que les `topPlanes` plans MSB
// (par exemple topPlanes=8 pour une estimation rapide 8 bits, ou 32 pour reconstruction exacte).
func (bs *BitSlice32) DecodeProgressive(topPlanes int, dst *[64]uint32) {
	clear(dst[:])
	if topPlanes <= 0 {
		return
	}
	if topPlanes > 32 {
		topPlanes = 32
	}
	startPlane := 32 - topPlanes
	for b := startPlane; b < 32; b++ {
		if (bs.NonEmpty>>uint(b))&1 == 0 {
			continue // Plan vide : court-circuit immédiat
		}
		p := bs.Planes[b]
		valBit := uint32(1) << uint(b)
		for p != 0 {
			idx := trailingZeros64(p)
			dst[idx] |= valBit
			p &= p - 1
		}
	}
}

func trailingZeros32(x uint32) int {
	if x == 0 {
		return 32
	}
	n := 0
	if (x & 0xFFFF) == 0 {
		n += 16
		x >>= 16
	}
	if (x & 0xFF) == 0 {
		n += 8
		x >>= 8
	}
	if (x & 0xF) == 0 {
		n += 4
		x >>= 4
	}
	if (x & 0x3) == 0 {
		n += 2
		x >>= 2
	}
	if (x & 0x1) == 0 {
		n++
	}
	return n
}
