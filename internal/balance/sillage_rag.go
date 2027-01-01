package balance

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"sillage"
)

// SillageRAGIndex compresse les embeddings de chunks (float32 -> uint8 via CodebookLUT)
// pour réduire l'empreinte RAM de 8x–16x et accélérer la recherche cosinus/L2 en cache L1/L2.
type SillageRAGIndex struct {
	mu       sync.RWMutex
	dim      int
	subDim   int
	root     string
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

func isRAGTextExt(ext string) bool {
	switch strings.ToLower(ext) {
	case ".go", ".c", ".h", ".cpp", ".hpp", ".rs", ".py", ".js", ".ts", ".tsx", ".jsx",
		".html", ".css", ".json", ".yaml", ".yml", ".toml", ".md", ".txt", ".sql", ".sh", ".ps1", ".bat", ".def":
		return true
	}
	return false
}

// IndexDirectory scanne un répertoire projet et indexe ses fichiers texte/code en chunks de 40 lignes.
func (idx *SillageRAGIndex) IndexDirectory(root string) (int, int, error) {
	absRoot, err := filepath.Abs(strings.TrimSpace(root))
	if err != nil {
		return 0, 0, err
	}
	var docIDs, texts []string
	filesCount := 0
	err = filepath.WalkDir(absRoot, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			if name == ".git" || name == "node_modules" || name == ".anubis_data" || strings.HasPrefix(name, "_backup") || name == "dist" || name == "build" {
				return filepath.SkipDir
			}
			return nil
		}
		if !isRAGTextExt(filepath.Ext(name)) {
			return nil
		}
		info, err := d.Info()
		if err != nil || info.Size() == 0 || info.Size() > 256*1024 {
			return nil
		}
		raw, err := os.ReadFile(p)
		if err != nil {
			return nil
		}
		rel, err := filepath.Rel(absRoot, p)
		if err != nil {
			rel = name
		}
		rel = filepath.ToSlash(rel)
		lines := strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n")
		filesCount++
		const chunkLines = 40
		const stepLines = 32
		for start := 0; start < len(lines); start += stepLines {
			end := start + chunkLines
			if end > len(lines) {
				end = len(lines)
			}
			body := strings.TrimSpace(strings.Join(lines[start:end], "\n"))
			if body != "" {
				docIDs = append(docIDs, fmt.Sprintf("%s:L%d-%d", rel, start+1, end))
				texts = append(texts, fmt.Sprintf("[%s L%d-%d]\n%s", rel, start+1, end, body))
			}
			if end == len(lines) {
				break
			}
		}
		return nil
	})
	if err != nil {
		return 0, 0, err
	}
	idx.Build(docIDs, texts)
	idx.mu.Lock()
	idx.root = absRoot
	idx.mu.Unlock()
	return filesCount, len(docIDs), nil
}

// Stats retourne le nombre de chunks indexés et le dossier source.
func (idx *SillageRAGIndex) Stats() (int, string) {
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	return len(idx.docIDs), idx.root
}

type ragSnapshot struct {
	Root   string   `json:"root"`
	DocIDs []string `json:"doc_ids"`
	Texts  []string `json:"texts"`
}

// Save persiste l'index RAG sur disque.
func (idx *SillageRAGIndex) Save(path string) error {
	idx.mu.RLock()
	snap := ragSnapshot{
		Root:   idx.root,
		DocIDs: append([]string(nil), idx.docIDs...),
		Texts:  append([]string(nil), idx.texts...),
	}
	idx.mu.RUnlock()
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	b, err := json.Marshal(snap)
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o644)
}

// Load recharge l'index RAG depuis le disque et reconstruit le CodebookLUT.
func (idx *SillageRAGIndex) Load(path string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var snap ragSnapshot
	if err := json.Unmarshal(b, &snap); err != nil {
		return err
	}
	idx.Build(snap.DocIDs, snap.Texts)
	idx.mu.Lock()
	idx.root = snap.Root
	idx.mu.Unlock()
	return nil
}
