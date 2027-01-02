package sillage

// ChunkedPolyArray découpe les jeux de données volumineux en segments indépendants
// (permet de dépasser la limite uint32 sur Offsets tout en gardant chaque table de chunk en L2/L3)
// et absorbe les écritures occasionnelles dans un tampon delta sans décalage O(N).
type ChunkedPolyArray struct {
	Length    int
	ChunkSize int
	Chunks    []PolyArray
	deltas    map[int]uint32
}

const defaultChunkSize = 1 << 20 // 1M éléments par segment (4 Mo brut)

// EncodeChunked encode src en segments polymorphes indépendants.
func EncodeChunked(src []uint32, chunkSize int) *ChunkedPolyArray {
	if chunkSize <= 0 {
		chunkSize = defaultChunkSize
	}
	// Aligne chunkSize sur 64 éléments
	chunkSize = ((chunkSize + 63) >> 6) << 6
	n := len(src)
	numChunks := (n + chunkSize - 1) / chunkSize
	chunks := make([]PolyArray, numChunks)
	for c := 0; c < numChunks; c++ {
		start := c * chunkSize
		end := min(start+chunkSize, n)
		chunks[c] = EncodePoly(src[start:end])
	}
	return &ChunkedPolyArray{
		Length:    n,
		ChunkSize: chunkSize,
		Chunks:    chunks,
	}
}

// Get lit l'élément idx en consultant d'abord le tampon delta puis le chunk cible en O(1).
func (ca *ChunkedPolyArray) Get(idx int) uint32 {
	if idx < 0 || idx >= ca.Length {
		return 0
	}
	if ca.deltas != nil {
		if v, ok := ca.deltas[idx]; ok {
			return v
		}
	}
	c := idx / ca.ChunkSize
	local := idx - c*ca.ChunkSize
	return ca.Chunks[c].Get(local)
}

// Set enregistre une modification dans le tampon delta sans décaler Values (O(1)).
func (ca *ChunkedPolyArray) Set(idx int, val uint32) {
	if idx < 0 || idx >= ca.Length {
		return
	}
	if ca.deltas == nil {
		ca.deltas = make(map[int]uint32, 64)
	}
	ca.deltas[idx] = val
}

// PendingDeltas retourne le nombre d'écritures en attente de recompaction.
func (ca *ChunkedPolyArray) PendingDeltas() int {
	return len(ca.deltas)
}

// Compact réintègre les deltas uniquement dans les chunks modifiés puis vide le tampon delta.
func (ca *ChunkedPolyArray) Compact() {
	if len(ca.deltas) == 0 {
		return
	}
	dirty := make(map[int][]int)
	for idx := range ca.deltas {
		c := idx / ca.ChunkSize
		dirty[c] = append(dirty[c], idx)
	}
	var zoneBuf [64]uint32
	for c, idxs := range dirty {
		pa := &ca.Chunks[c]
		full := make([]uint32, pa.Length)
		for z := 0; z < len(pa.Offsets); z++ {
			pa.DecodeZone(z, &zoneBuf)
			base := z << 6
			copyLen := min(64, pa.Length-base)
			copy(full[base:base+copyLen], zoneBuf[:copyLen])
		}
		baseChunk := c * ca.ChunkSize
		for _, gIdx := range idxs {
			full[gIdx-baseChunk] = ca.deltas[gIdx]
		}
		ca.Chunks[c] = EncodePoly(full)
	}
	clear(ca.deltas)
}
