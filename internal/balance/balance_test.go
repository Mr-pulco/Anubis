package balance

import (
	"os"
	"path/filepath"
	"testing"

	"anubis/internal/engine"
)

func TestArchiveStoreANUBIS01Alignment(t *testing.T) {
	dir := t.TempDir()
	store, err := NewArchiveStore(dir)
	if err != nil {
		t.Fatalf("NewArchiveStore: %v", err)
	}

	tok := NewTokenizer()
	tokens := tok.Encode("func main() { fmt.Println(\"Anubis\") }")
	chunk := engine.TokenChunk{
		ChunkID: 42,
		Tokens:  tokens,
		Flags:   engine.ChunkFlagReinjected,
		RawText: "func main() { fmt.Println(\"Anubis\") }",
	}

	if _, err := store.AppendChunk("code_go", chunk); err != nil {
		t.Fatalf("AppendChunk: %v", err)
	}

	st, err := os.Stat(filepath.Join(dir, "code_go.anubis01"))
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if st.Size()%PageAlign != 0 {
		t.Fatalf("taille fichier %d non alignée sur %d octets", st.Size(), PageAlign)
	}

	chunks, err := store.ReadAllChunks("code_go")
	if err != nil {
		t.Fatalf("ReadAllChunks: %v", err)
	}
	if len(chunks) != 1 || chunks[0].ChunkID != 42 || len(chunks[0].Tokens) != len(tokens) {
		t.Fatalf("chunk relu incohérent: %+v", chunks)
	}
}

func TestCompactorBM25AndPromptLookup(t *testing.T) {
	dir := t.TempDir()
	store, _ := NewArchiveStore(dir)
	tok := NewTokenizer()
	comp := NewCompactor(tok, store)
	defer comp.Close()

	msgs := []Message{
		{Role: "system", Content: "Tu es Anubis moteur hybride."},
		{Role: "user", Content: "Discussion ancienne sur la météo et la cuisine."},
		{Role: "assistant", Content: "Il fait beau aujourd'hui avec des nuages."},
		{Role: "user", Content: "Implémentation de cudaStream_t et DoubleBufferPool pour sm_86."},
		{Role: "assistant", Content: "Utilise cudaMemcpyAsync sur dma_stream et compute_stream."},
		{Role: "user", Content: "Comment optimiser dma_stream sur RTX 3050 ?"},
	}

	policy := engine.CompactorPolicy{
		MaxContextTokens: 45,
		RecentTurnsKeep:  2,
		EnableDoublePass: true,
		RAGPartitionID:   "code_go",
	}

	res := comp.Compact(msgs, policy)
	if res.CompactedTokens == 0 || res.CompactedTokens > res.OriginalTokens {
		t.Fatalf("compaction invalide: orig=%d compacted=%d", res.OriginalTokens, res.CompactedTokens)
	}

	// Test Prompt Lookup Decoding (Section 12.1)
	seq := []int32{10, 20, 30, 40, 50, 60, 10, 20, 30}
	draft := PromptLookupSpeculate(seq, 3, 2)
	if len(draft) != 2 || draft[0] != 40 || draft[1] != 50 {
		t.Fatalf("PromptLookupSpeculate attendu [40 50], obtenu %v", draft)
	}
}
