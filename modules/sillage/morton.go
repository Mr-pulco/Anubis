package sillage

// spreadBits16 insère un bit zéro entre chaque bit d'un entier 16 bits (entrelacement Morton 2D).
func spreadBits16(x uint32) uint32 {
	x &= 0xFFFF
	x = (x | (x << 8)) & 0x00FF00FF
	x = (x | (x << 4)) & 0x0F0F0F0F
	x = (x | (x << 2)) & 0x33333333
	x = (x | (x << 1)) & 0x55555555
	return x
}

func compactBits16(x uint32) uint32 {
	x &= 0x55555555
	x = (x | (x >> 1)) & 0x33333333
	x = (x | (x >> 2)) & 0x0F0F0F0F
	x = (x | (x >> 4)) & 0x00FF00FF
	x = (x | (x >> 8)) & 0x0000FFFF
	return x
}

// MortonEncode2D calcule le code Z-order (courbe de Morton) pour des coordonnées (x, y) 16 bits.
func MortonEncode2D(x, y uint16) uint32 {
	return spreadBits16(uint32(x)) | (spreadBits16(uint32(y)) << 1)
}

// MortonDecode2D extrait les coordonnées (x, y) depuis un code de Morton 32 bits.
func MortonDecode2D(code uint32) (x, y uint16) {
	return uint16(compactBits16(code)), uint16(compactBits16(code >> 1))
}

// ReorderMorton2D réordonne une matrice carrée/rectangulaire (width x height, puissances de 2)
// selon la courbe de Morton pour regrouper les valeurs spatialement voisines avant encodage Sillage.
func ReorderMorton2D(src []uint32, width, height int) []uint32 {
	if width <= 0 || height <= 0 || len(src) < width*height {
		return nil
	}
	dst := make([]uint32, width*height)
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			z := int(MortonEncode2D(uint16(x), uint16(y)))
			if z < len(dst) {
				dst[z] = src[y*width+x]
			}
		}
	}
	return dst
}
