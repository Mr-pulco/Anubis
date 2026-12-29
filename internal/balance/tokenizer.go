package balance

import (
	"hash/fnv"
	"strings"
	"sync"
	"unicode"
)

// Tokenizer fournit une tokenisation rapide, déterministe et réversible en []int32
// pour manipuler les blocs pré-tokenisés sans passer par du JSON brut.
// Lorsque un vocabulaire GGUF est chargé, ses tokens peuvent être enregistrés dedans.
type Tokenizer struct {
	mu      sync.RWMutex
	strToID map[string]int32
	idToStr map[int32]string
	nextID  int32
}

func NewTokenizer() *Tokenizer {
	t := &Tokenizer{
		strToID: make(map[string]int32, 4096),
		idToStr: make(map[int32]string, 4096),
		nextID:  100, // 0..99 réservés aux tokens spéciaux (BOS, EOS, PAD, etc.)
	}
	t.idToStr[1] = "<|bos|>"
	t.idToStr[2] = "<|eos|>"
	t.strToID["<|bos|>"] = 1
	t.strToID["<|eos|>"] = 2
	return t
}

// SplitWords découpe une chaîne en unités lexicales (mots, ponctuation, identifiants).
func SplitWords(text string) []string {
	var out []string
	var cur strings.Builder
	flush := func() {
		if cur.Len() > 0 {
			out = append(out, cur.String())
			cur.Reset()
		}
	}
	for _, r := range text {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' {
			cur.WriteRune(r)
		} else if unicode.IsSpace(r) {
			flush()
		} else {
			flush()
			out = append(out, string(r))
		}
	}
	flush()
	return out
}

// Encode convertit un texte en tranche []int32.
func (t *Tokenizer) Encode(text string) []int32 {
	words := SplitWords(text)
	if len(words) == 0 {
		return nil
	}
	tokens := make([]int32, 0, len(words))

	t.mu.Lock()
	defer t.mu.Unlock()
	for _, w := range words {
		id, ok := t.strToID[w]
		if !ok {
			// Attribution stable dans le vocabulaire dynamique
			id = t.nextID
			t.nextID++
			t.strToID[w] = id
			t.idToStr[id] = w
		}
		tokens = append(tokens, id)
	}
	return tokens
}

// Decode reconstruit une approximation lisible depuis []int32.
func (t *Tokenizer) Decode(tokens []int32) string {
	t.mu.RLock()
	defer t.mu.RUnlock()
	parts := make([]string, 0, len(tokens))
	for _, id := range tokens {
		if s, ok := t.idToStr[id]; ok {
			parts = append(parts, s)
		} else {
			parts = append(parts, "")
		}
	}
	return strings.Join(parts, " ")
}

// TokenText retourne le lexème associé à un ID si connu.
func (t *Tokenizer) TokenText(id int32) string {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.idToStr[id]
}

// HashTokenID fournit un ID déterministe hors vocabulaire (utile pour l'adressage stateless).
func HashTokenID(word string) int32 {
	h := fnv.New32a()
	_, _ = h.Write([]byte(strings.ToLower(word)))
	return int32(h.Sum32()&0x7FFFFFFF) + 100
}
