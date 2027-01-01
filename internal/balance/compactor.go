package balance

import (
	"math"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"anubis/internal/engine"
)

// Message représente un tour logique entrant depuis l'API OpenAI-compat.
type Attachment struct {
	Type          string `json:"type"` // image | video | audio | url
	Name          string `json:"name,omitempty"`
	Mime          string `json:"mime,omitempty"`
	URL           string `json:"url,omitempty"`
	Size          int64  `json:"size,omitempty"`
	DataURL       string `json:"data_url,omitempty"`
	ExtractedText string `json:"extracted_text,omitempty"`
}

type Message struct {
	Role        string       `json:"role"`
	Content     string       `json:"content"`
	Attachments []Attachment `json:"attachments,omitempty"`
}

// CompactResult retourne les chunks retenus et les statistiques de compaction.
type CompactResult struct {
	Chunks            []engine.TokenChunk
	FlatTokens        []int32
	OriginalTokens    int
	CompactedTokens   int
	ArchivedCount     int
	ReinjectedCount   int
	DurationMs        float64
}

// Compactor implémente "La Balance" (Section 4 & 12.1) :
// Zone Fixe (tête), Zone Active (queue), Zone Filtrée (BM25 + regex),
// réinjection double passe depuis ANUBIS01 NVMe, indexation asynchrone et Prompt Lookup Decoding.
type Compactor struct {
	mu          sync.RWMutex
	tokenizer   *Tokenizer
	archive     *ArchiveStore
	nextChunkID atomic.Uint64

	// Index en RAM par partition pour les recherches rapides / double passe
	coldIndex map[string][]engine.TokenChunk
	// Canal d'indexation en tâche de fond (Section 4.5)
	asyncCh chan asyncIndexJob
	stopCh  chan struct{}
}

type asyncIndexJob struct {
	partition string
	chunk     engine.TokenChunk
}

func NewCompactor(tok *Tokenizer, archive *ArchiveStore) *Compactor {
	c := &Compactor{
		tokenizer: tok,
		archive:   archive,
		coldIndex: make(map[string][]engine.TokenChunk),
		asyncCh:   make(chan asyncIndexJob, 128),
		stopCh:    make(chan struct{}),
	}
	go c.backgroundIndexer()
	return c
}

func (c *Compactor) Close() {
	select {
	case <-c.stopCh:
	default:
		close(c.stopCh)
	}
}

func (c *Compactor) backgroundIndexer() {
	for {
		select {
		case <-c.stopCh:
			return
		case job := <-c.asyncCh:
			if c.archive != nil {
				_, _ = c.archive.AppendChunk(job.partition, job.chunk)
			}
			c.mu.Lock()
			c.coldIndex[job.partition] = append(c.coldIndex[job.partition], job.chunk)
			c.mu.Unlock()
		}
	}
}

// IndexAsync archive et indexe un tour en tâche de fond sans bloquer la diffusion SSE.
func (c *Compactor) IndexAsync(partition string, text string) {
	if strings.TrimSpace(text) == "" {
		return
	}
	tokens := c.tokenizer.Encode(text)
	chunk := engine.TokenChunk{
		ChunkID:    c.nextChunkID.Add(1),
		Tokens:     tokens,
		TokenCount: uint32(len(tokens)),
		RawText:    text,
		Partition:  partition,
		CreatedAt:  time.Now().Unix(),
	}
	select {
	case c.asyncCh <- asyncIndexJob{partition: partition, chunk: chunk}:
	default:
		// File pleine : on ignore sans bloquer la latence critique
	}
}

// Compact applique le pipeline complet de La Balance sur un historique de messages.
func (c *Compactor) Compact(messages []Message, policy engine.CompactorPolicy) CompactResult {
	start := time.Now()
	if policy.MaxContextTokens <= 0 {
		policy.MaxContextTokens = 16384
	}
	if policy.RecentTurnsKeep <= 0 {
		policy.RecentTurnsKeep = 4
	}
	if policy.BM25K1 <= 0 {
		policy.BM25K1 = 1.5
	}
	if policy.BM25B <= 0 {
		policy.BM25B = 0.75
	}
	if policy.RAGPartitionID == "" {
		policy.RAGPartitionID = "default"
	}

	var headChunks []engine.TokenChunk
	var middleChunks []engine.TokenChunk
	var tailChunks []engine.TokenChunk

	// Découpage en 3 zones : Fixe (system), Milieu, Active (queue récente)
	nonSystem := make([]Message, 0, len(messages))
	for _, m := range messages {
		if m.Role == "system" {
			toks := c.tokenizer.Encode(m.Content)
			headChunks = append(headChunks, engine.TokenChunk{
				ChunkID:    c.nextChunkID.Add(1),
				Tokens:     toks,
				TokenCount: uint32(len(toks)),
				Flags:      engine.ChunkFlagPinnedSystem,
				Role:       "system",
				RawText:    m.Content,
				Partition:  policy.RAGPartitionID,
				CreatedAt:  time.Now().Unix(),
			})
		} else {
			nonSystem = append(nonSystem, m)
		}
	}

	splitIdx := len(nonSystem) - policy.RecentTurnsKeep
	if splitIdx < 0 {
		splitIdx = 0
	}

	for i, m := range nonSystem {
		toks := c.tokenizer.Encode(m.Content)
		ch := engine.TokenChunk{
			ChunkID:    c.nextChunkID.Add(1),
			Tokens:     toks,
			TokenCount: uint32(len(toks)),
			Role:       m.Role,
			RawText:    m.Content,
			Partition:  policy.RAGPartitionID,
			CreatedAt:  time.Now().Unix(),
		}
		if i < splitIdx {
			middleChunks = append(middleChunks, ch)
		} else {
			ch.Flags = engine.ChunkFlagRecentQueue
			tailChunks = append(tailChunks, ch)
		}
	}

	origTokens := 0
	for _, ch := range headChunks {
		origTokens += len(ch.Tokens)
	}
	for _, ch := range middleChunks {
		origTokens += len(ch.Tokens)
	}
	for _, ch := range tailChunks {
		origTokens += len(ch.Tokens)
	}

	// Requête = dernier message utilisateur
	queryText := ""
	if len(nonSystem) > 0 {
		queryText = nonSystem[len(nonSystem)-1].Content
	}
	queryTokens := c.tokenizer.Encode(queryText)

	// Compilation des regex protégées
	var protectedRe []*regexp.Regexp
	for _, pattern := range policy.ProtectedRegexes {
		if re, err := regexp.Compile(pattern); err == nil {
			protectedRe = append(protectedRe, re)
		}
	}

	// Calcul budget restant pour le milieu
	used := 0
	for _, ch := range headChunks {
		used += len(ch.Tokens)
	}
	for _, ch := range tailChunks {
		used += len(ch.Tokens)
	}
	budgetMiddle := policy.MaxContextTokens - used
	if budgetMiddle < 0 {
		budgetMiddle = 0
	}

	// Scoring BM25 sur la zone milieu
	scoreBM25(middleChunks, queryTokens, policy.BM25K1, policy.BM25B)
	for i := range middleChunks {
		for _, re := range protectedRe {
			if re.MatchString(middleChunks[i].RawText) {
				middleChunks[i].BM25Score += 50.0 // Boost fort pour règles/symboles protégés
			}
		}
	}

	// Sélection des meilleurs blocs du milieu dans le budget
	type idxChunk struct {
		origIdx int
		chunk   engine.TokenChunk
	}
	ranked := make([]idxChunk, len(middleChunks))
	for i, ch := range middleChunks {
		ranked[i] = idxChunk{origIdx: i, chunk: ch}
	}
	sort.Slice(ranked, func(i, j int) bool {
		return ranked[i].chunk.BM25Score > ranked[j].chunk.BM25Score
	})

	var keptMiddle []idxChunk
	archivedCount := 0
	for _, item := range ranked {
		if len(item.chunk.Tokens) <= budgetMiddle {
			keptMiddle = append(keptMiddle, item)
			budgetMiddle -= len(item.chunk.Tokens)
		} else {
			// Archivage froid NVMe en tâche de fond
			archivedCount++
			select {
			case c.asyncCh <- asyncIndexJob{partition: policy.RAGPartitionID, chunk: item.chunk}:
			default:
			}
		}
	}

	// Restauration de l'ordre chronologique du milieu
	sort.Slice(keptMiddle, func(i, j int) bool {
		return keptMiddle[i].origIdx < keptMiddle[j].origIdx
	})

	// Double passe : réinjection ciblée depuis l'archive froide si un symbole de la requête manque
	var reinjected []engine.TokenChunk
	if policy.EnableDoublePass && budgetMiddle > 64 && len(queryTokens) > 0 {
		reinjected = c.doublePassReinject(policy.RAGPartitionID, queryTokens, headChunks, tailChunks, budgetMiddle)
	}

	finalChunks := make([]engine.TokenChunk, 0, len(headChunks)+len(reinjected)+len(keptMiddle)+len(tailChunks))
	finalChunks = append(finalChunks, headChunks...)
	finalChunks = append(finalChunks, reinjected...)
	for _, item := range keptMiddle {
		finalChunks = append(finalChunks, item.chunk)
	}
	finalChunks = append(finalChunks, tailChunks...)

	flat := make([]int32, 0, origTokens)
	for _, ch := range finalChunks {
		flat = append(flat, ch.Tokens...)
	}

	return CompactResult{
		Chunks:          finalChunks,
		FlatTokens:      flat,
		OriginalTokens:  origTokens,
		CompactedTokens: len(flat),
		ArchivedCount:   archivedCount,
		ReinjectedCount: len(reinjected),
		DurationMs:      float64(time.Since(start).Microseconds()) / 1000.0,
	}
}

func (c *Compactor) doublePassReinject(partition string, queryTokens []int32, head, tail []engine.TokenChunk, budget int) []engine.TokenChunk {
	present := make(map[int32]struct{}, 256)
	for _, ch := range head {
		for _, t := range ch.Tokens {
			present[t] = struct{}{}
		}
	}
	for _, ch := range tail {
		for _, t := range ch.Tokens {
			present[t] = struct{}{}
		}
	}

	var missing []int32
	for _, qt := range queryTokens {
		if _, ok := present[qt]; !ok {
			missing = append(missing, qt)
		}
	}
	if len(missing) == 0 {
		return nil
	}

	c.mu.RLock()
	candidates := append([]engine.TokenChunk(nil), c.coldIndex[partition]...)
	c.mu.RUnlock()

	if len(candidates) == 0 && c.archive != nil {
		if loaded, err := c.archive.ReadAllChunks(partition); err == nil {
			candidates = loaded
		}
	}
	if len(candidates) == 0 {
		return nil
	}

	scoreBM25(candidates, missing, 1.5, 0.75)
	sort.Slice(candidates, func(i, j int) bool {
		return candidates[i].BM25Score > candidates[j].BM25Score
	})

	var out []engine.TokenChunk
	for _, cand := range candidates {
		if cand.BM25Score <= 0 {
			break
		}
		if len(cand.Tokens) <= budget {
			cand.Flags |= engine.ChunkFlagReinjected
			out = append(out, cand)
			budget -= len(cand.Tokens)
			if len(out) >= 2 {
				break
			}
		}
	}
	return out
}

// scoreBM25 calcule le score BM25 directement sur les []int32 (zéro regex/JSON).
func scoreBM25(docs []engine.TokenChunk, query []int32, k1, b float64) {
	n := float64(len(docs))
	if n == 0 || len(query) == 0 {
		return
	}

	totalLen := 0
	docFreq := make(map[int32]int, len(query))
	querySet := make(map[int32]struct{}, len(query))
	for _, q := range query {
		querySet[q] = struct{}{}
	}

	tfs := make([]map[int32]int, len(docs))
	for i, d := range docs {
		totalLen += len(d.Tokens)
		tf := make(map[int32]int)
		seen := make(map[int32]struct{})
		for _, tok := range d.Tokens {
			if _, inQ := querySet[tok]; inQ {
				tf[tok]++
				if _, ok := seen[tok]; !ok {
					seen[tok] = struct{}{}
					docFreq[tok]++
				}
			}
		}
		tfs[i] = tf
	}

	avgDL := float64(totalLen) / n
	if avgDL == 0 {
		avgDL = 1
	}

	for i := range docs {
		dl := float64(len(docs[i].Tokens))
		score := 0.0
		for q := range querySet {
			tf := float64(tfs[i][q])
			if tf == 0 {
				continue
			}
			df := float64(docFreq[q])
			idf := math.Log(1.0 + (n-df+0.5)/(df+0.5))
			num := tf * (k1 + 1.0)
			den := tf + k1*(1.0-b+b*(dl/avgDL))
			score += idf * (num / den)
		}
		docs[i].BM25Score = float32(score)
	}
}

// PromptLookupSpeculate implémente l'extension 12.1 (Prompt Lookup Decoding) :
// recherche un n-gram de suffixe dans l'historique pré-tokenisé []int32 pour proposer
// des tokens candidats spéculatifs avec 0 Mo de VRAM supplémentaire.
func PromptLookupSpeculate(contextTokens []int32, ngramSize int, maxDraft int) []int32 {
	if ngramSize <= 0 {
		ngramSize = 3
	}
	if maxDraft <= 0 {
		maxDraft = 4
	}
	n := len(contextTokens)
	if n < ngramSize+2 {
		return nil
	}
	needle := contextTokens[n-ngramSize:]
	// Recherche du match le plus récent dans les 768 derniers tokens (O(1) même en long contexte)
	minIdx := n - 768
	if minIdx < 0 {
		minIdx = 0
	}
	for i := n - ngramSize - 1; i >= minIdx; i-- {
		match := true
		for j := 0; j < ngramSize; j++ {
			if contextTokens[i+j] != needle[j] {
				match = false
				break
			}
		}
		if match {
			start := i + ngramSize
			end := start + maxDraft
			if end > n-ngramSize {
				end = n - ngramSize
			}
			if end > start {
				out := make([]int32, end-start)
				copy(out, contextTokens[start:end])
				return out
			}
		}
	}
	return nil
}
