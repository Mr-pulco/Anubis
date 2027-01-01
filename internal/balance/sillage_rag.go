package balance

import (
	"math"
	"sort"
	"sync"

	"sillage"
)

// SillageRAGIndex compresse les embeddings de chunks (float32 -> uint8 via CodebookLUT)
// pour réduire l'empreinte RAM de 8x–16x et accélérer la recherche cosinus/L2 en cache L1/L2.
type SillageRAGIndex struct {
	mu       sync.RWMutex
	dim      int
	subDim   int
	codebook *sillage.CodebookLUT
	docIDs   []string
	texts    []string
	codes    [][]uint8 // codes quantifiés par document
}

// NewSillageRAGIndex crée un index RAG quantifié par Sillage CodebookLUT.
func NewSillageRAGIndex(dim, subDim int) *SillageRAGIndex {
	if dim <= 0 {
		dim = 64
	}
	if subDim <= 0 || dim%subDim != 0 {
		subDim = 4
	}
	return &SillageRAGIndex{
		dim:    dim,
		subDim: subDim,
	}
}

// EmbedTextTrigram produit un embedding déterministe léger (dim floats normalisés) sans appel modèle.
func EmbedTextTrigram(text string, dim int) []float32 {
	vec := make([]float32, dim)
	if len(text) == 0 || dim <= 0 {
		return vec
	}
	for i := 0; i < len(text); i++ {
		var h uint32 = 2166136261
		for k := 0; k < 3 && i+k < len(text); k++ {
			b := text[i+k]
			if b >= 'A' && b <= 'Z' {
				b += 32
			}
			h ^= uint32(b)
			h *= 16777619
		}
		idx := int(h % uint32(dim))
		vec[idx] += 1.0
	}
	var norm float64
	for _, v := range vec {
		norm += float64(v * v)
	}
	if norm > 0 {
		inv := float32(1.0 / math.Sqrt(norm))
		for i := range vec {
			vec[i] *= inv
		}
	}
	return vec
}

// Build entraîne le dictionnaire Sillage CodebookLUT et compresse tous les documents.
func (idx *SillageRAGIndex) Build(docIDs, texts []string) {
	idx.mu.Lock()
	defer idx.mu.Unlock()

	n := min(len(docIDs), len(texts))
	idx.docIDs = append([]string(nil), docIDs[:n]...)
	idx.texts = append([]string(nil), texts[:n]...)
	idx.codes = make([][]uint8, n)
	if n == 0 {
		idx.codebook = nil
		return
	}

	raw := make([]float32, 0, n*idx.dim)
	vecs := make([][]float32, n)
	for i := 0; i < n; i++ {
		v := EmbedTextTrigram(texts[i], idx.dim)
		vecs[i] = v
		raw = append(raw, v...)
	}
	idx.codebook = sillage.BuildCodebookLUT(raw, idx.subDim, 64, 6)
	if idx.codebook != nil {
		for i := 0; i < n; i++ {
			idx.codes[i] = idx.codebook.Encode(vecs[i])
		}
	}
}

// RAGHit représente un résultat de recherche sémantique compacte Sillage.
type RAGHit struct {
	DocID string  `json:"doc_id"`
	Text  string  `json:"text"`
	Score float32 `json:"score"`
}

// Search retrouve les topK documents les plus proches en reconstruisant depuis le CodebookLUT L1/L2.
func (idx *SillageRAGIndex) Search(query string, topK int) []RAGHit {
	idx.mu.RLock()
	defer idx.mu.RUnlock()

	if idx.codebook == nil || len(idx.codes) == 0 || topK <= 0 {
		return nil
	}
	qv := EmbedTextTrigram(query, idx.dim)
	decoded := make([]float32, idx.dim)

	hits := make([]RAGHit, 0, len(idx.codes))
	for i, c := range idx.codes {
		idx.codebook.Decode(c, decoded)
		var dot float32
		for d := 0; d < idx.dim; d++ {
			dot += qv[d] * decoded[d]
		}
		hits = append(hits, RAGHit{
			DocID: idx.docIDs[i],
			Text:  idx.texts[i],
			Score: dot,
		})
	}
	sort.Slice(hits, func(i, j int) bool { return hits[i].Score > hits[j].Score })
	if len(hits) > topK {
		hits = hits[:topK]
	}
	return hits
}
