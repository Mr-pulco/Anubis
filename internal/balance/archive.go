package balance

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"anubis/internal/engine"
)

const (
	// AnubisMagic correspond à 0x414E554249533031 ("ANUBIS01") - Section 9.
	AnubisMagic uint64 = 0x414E554249533031
	// PageAlign = 4 096 octets pour compatibilité Direct I/O / mmap.
	PageAlign = 4096
)

var (
	ErrInvalidMagic   = errors.New("anubis01: magic header invalide")
	ErrCorruptedBlock = errors.New("anubis01: bloc tronqué ou corrompu")
)

// ArchiveStore gère le stockage froid aligné 4 096 octets (ANUBIS01) sur NVMe,
// cloisonné par partition RAG (rag_partition_id).
type ArchiveStore struct {
	mu      sync.RWMutex
	baseDir string
}

func NewArchiveStore(baseDir string) (*ArchiveStore, error) {
	if err := os.MkdirAll(baseDir, 0o755); err != nil {
		return nil, err
	}
	return &ArchiveStore{baseDir: baseDir}, nil
}

func (s *ArchiveStore) partitionPath(partition string) string {
	if partition == "" {
		partition = "default"
	}
	clean := filepath.Base(partition)
	return filepath.Join(s.baseDir, clean+".anubis01")
}

func alignUp(n int, align int) int {
	rem := n % align
	if rem == 0 {
		return n
	}
	return n + (align - rem)
}

// AppendChunk écrit un TokenChunk au format binaire ANUBIS01 aligné sur 4 096 octets :
// - En-tête de 4 096 octets : [magic:8][chunk_id:8][token_count:4][flags:4][text_len:4][reserved...]
// - Payload brut int32[] + texte brut optionnel, paddé au prochain multiple de 4 096 octets.
func (s *ArchiveStore) AppendChunk(partition string, chunk engine.TokenChunk) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	path := s.partitionPath(partition)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|os.O_APPEND, 0o644)
	if err != nil {
		return 0, err
	}
	defer f.Close()

	stat, err := f.Stat()
	if err != nil {
		return 0, err
	}
	offset := stat.Size()

	header := make([]byte, PageAlign)
	binary.LittleEndian.PutUint64(header[0:8], AnubisMagic)
	binary.LittleEndian.PutUint64(header[8:16], chunk.ChunkID)
	binary.LittleEndian.PutUint32(header[16:20], uint32(len(chunk.Tokens)))
	binary.LittleEndian.PutUint32(header[20:24], chunk.Flags)
	rawBytes := []byte(chunk.RawText)
	binary.LittleEndian.PutUint32(header[24:28], uint32(len(rawBytes)))

	payloadRawLen := len(chunk.Tokens)*4 + len(rawBytes)
	payloadAlignedLen := alignUp(payloadRawLen, PageAlign)
	if payloadAlignedLen == 0 {
		payloadAlignedLen = PageAlign
	}

	payload := make([]byte, payloadAlignedLen)
	for i, tok := range chunk.Tokens {
		binary.LittleEndian.PutUint32(payload[i*4:(i+1)*4], uint32(tok))
	}
	copy(payload[len(chunk.Tokens)*4:], rawBytes)

	if _, err := f.Write(header); err != nil {
		return 0, err
	}
	if _, err := f.Write(payload); err != nil {
		return 0, err
	}
	return offset, nil
}

// ReadAllChunks lit séquentiellement tous les blocs ANUBIS01 d'une partition.
func (s *ArchiveStore) ReadAllChunks(partition string) ([]engine.TokenChunk, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	path := s.partitionPath(partition)
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}

	var chunks []engine.TokenChunk
	pos := 0
	for pos+PageAlign <= len(data) {
		hdr := data[pos : pos+PageAlign]
		magic := binary.LittleEndian.Uint64(hdr[0:8])
		if magic != AnubisMagic {
			return nil, fmt.Errorf("%w à l'offset %d", ErrInvalidMagic, pos)
		}
		chunkID := binary.LittleEndian.Uint64(hdr[8:16])
		tokCount := binary.LittleEndian.Uint32(hdr[16:20])
		flags := binary.LittleEndian.Uint32(hdr[20:24])
		textLen := binary.LittleEndian.Uint32(hdr[24:28])
		pos += PageAlign

		payloadRawLen := int(tokCount)*4 + int(textLen)
		payloadAlignedLen := alignUp(payloadRawLen, PageAlign)
		if payloadAlignedLen == 0 {
			payloadAlignedLen = PageAlign
		}
		if pos+payloadAlignedLen > len(data) {
			return nil, ErrCorruptedBlock
		}

		payload := data[pos : pos+payloadAlignedLen]
		tokens := make([]int32, tokCount)
		for i := uint32(0); i < tokCount; i++ {
			tokens[i] = int32(binary.LittleEndian.Uint32(payload[i*4 : (i+1)*4]))
		}
		rawText := ""
		if textLen > 0 {
			rawText = string(payload[int(tokCount)*4 : int(tokCount)*4+int(textLen)])
		}

		chunks = append(chunks, engine.TokenChunk{
			ChunkID:    chunkID,
			Tokens:     tokens,
			TokenCount: tokCount,
			Flags:      flags,
			RawText:    rawText,
			Partition:  partition,
		})
		pos += payloadAlignedLen
	}
	return chunks, nil
}
