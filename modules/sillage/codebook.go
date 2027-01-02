package sillage

import "math"

// CodebookLUT compresse des vecteurs float32 par quantification vectorielle (dictionnaire compact
// conçu pour tenir intégralement dans le cache L1/L2 : 32 Ko à 512 Ko).
type CodebookLUT struct {
	Dim       int       // Dimension d'un sous-vecteur (ex. 4 ou 8)
	NumCodes  int       // Nombre d'entrées dans le dictionnaire (<= 256 pour indices uint8)
	Centroids []float32 // Taille NumCodes * Dim, résident en L1/L2
}

// BuildCodebookLUT construit un dictionnaire de taille <= 256 par sous-échantillonnage
// et k-means léger (pour baking hors-ligne / fonderie).
func BuildCodebookLUT(data []float32, dim, numCodes, iters int) *CodebookLUT {
	if dim <= 0 || numCodes <= 0 || numCodes > 256 || len(data) < dim {
		return nil
	}
	nVecs := len(data) / dim
	if numCodes > nVecs {
		numCodes = nVecs
	}
	if iters <= 0 {
		iters = 8
	}

	centroids := make([]float32, numCodes*dim)
	// Initialisation type k-means++ déterministe : choisit les vecteurs les plus distants
	copy(centroids[0:dim], data[0:dim])
	for c := 1; c < numCodes; c++ {
		bestV := 0
		var bestMinDist float32 = -1
		for v := 0; v < nVecs; v++ {
			vec := data[v*dim : (v+1)*dim]
			minDist := float32(math.MaxFloat32)
			for k := 0; k < c; k++ {
				cOff := k * dim
				var d float32
				for dimIdx := 0; dimIdx < dim; dimIdx++ {
					diff := vec[dimIdx] - centroids[cOff+dimIdx]
					d += diff * diff
				}
				if d < minDist {
					minDist = d
				}
			}
			if minDist > bestMinDist {
				bestMinDist = minDist
				bestV = v
			}
		}
		copy(centroids[c*dim:(c+1)*dim], data[bestV*dim:(bestV+1)*dim])
	}

	sums := make([]float64, numCodes*dim)
	counts := make([]int, numCodes)
	for it := 0; it < iters; it++ {
		clear(sums)
		clear(counts)
		for v := 0; v < nVecs; v++ {
			vec := data[v*dim : (v+1)*dim]
			bestC := nearestCentroid(vec, centroids, dim, numCodes)
			counts[bestC]++
			cOff := bestC * dim
			for d := 0; d < dim; d++ {
				sums[cOff+d] += float64(vec[d])
			}
		}
		for c := 0; c < numCodes; c++ {
			if counts[c] == 0 {
				continue
			}
			inv := 1.0 / float64(counts[c])
			cOff := c * dim
			for d := 0; d < dim; d++ {
				centroids[cOff+d] = float32(sums[cOff+d] * inv)
			}
		}
	}

	return &CodebookLUT{
		Dim:       dim,
		NumCodes:  numCodes,
		Centroids: centroids,
	}
}

func nearestCentroid(vec, centroids []float32, dim, numCodes int) int {
	bestC := 0
	bestDist := float32(math.MaxFloat32)
	for c := 0; c < numCodes; c++ {
		cOff := c * dim
		var dist float32
		for d := 0; d < dim; d++ {
			diff := vec[d] - centroids[cOff+d]
			dist += diff * diff
		}
		if dist < bestDist {
			bestDist = dist
			bestC = c
		}
	}
	return bestC
}

// Encode quantifie data en indices 1 octet (réduction 4*Dim -> 1 octet, ex. 16x pour Dim=4).
func (cb *CodebookLUT) Encode(data []float32) []uint8 {
	nVecs := len(data) / cb.Dim
	indices := make([]uint8, nVecs)
	for v := 0; v < nVecs; v++ {
		vec := data[v*cb.Dim : (v+1)*cb.Dim]
		indices[v] = uint8(nearestCentroid(vec, cb.Centroids, cb.Dim, cb.NumCodes))
	}
	return indices
}

// Decode reconstruit les flottants depuis le cache L1/L2 via les indices courts.
func (cb *CodebookLUT) Decode(indices []uint8, dst []float32) {
	n := min(len(indices), len(dst)/cb.Dim)
	for i := 0; i < n; i++ {
		c := int(indices[i])
		if c >= cb.NumCodes {
			continue
		}
		copy(dst[i*cb.Dim:(i+1)*cb.Dim], cb.Centroids[c*cb.Dim:(c+1)*cb.Dim])
	}
}
