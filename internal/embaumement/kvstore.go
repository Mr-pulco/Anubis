package embaumement

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"
)

const KVBinMagic uint64 = 0x414E554B5642494E // "ANUKVBIN"

var ErrInvalidKVBin = errors.New("embaumement: fichier .kvbin invalide ou corrompu")

// KVSnapshot représente un état KV / Gated DeltaNet embaumé pour rechargement instantané
// d'un system prompt sans recalcul (Section 2 & 6).
type KVSnapshot struct {
	PresetID        string
	PromptHash      [32]byte
	TokenCount      uint32
	PrecisionBits   uint8 // 16 = FP16, 8 = Q8, 4 = Q4 (Decaying Precision KV - Section 12.5)
	GDNStateBytes   []byte
	KVCacheBytes    []byte
	CreatedAtUnix   int64
}

// CoWBranch représente une branche Copy-on-Write de l'état KV/GDN (Section 12.2).
type CoWBranch struct {
	BranchID   uint64
	ParentID   uint64
	BaseState  *KVSnapshot // Partagé en lecture seule jusqu'à modification
	DeltaPages map[uint32][]byte
	CreatedAt  time.Time
}

// Store gère le cache disque (*.kvbin) et les branches CoW en RAM.
type Store struct {
	mu           sync.RWMutex
	dir          string
	memCache     map[string]*KVSnapshot
	branches     map[uint64]*CoWBranch
	nextBranchID atomic.Uint64
	forkCount    atomic.Uint64
}

func NewStore(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	return &Store{
		dir:      dir,
		memCache: make(map[string]*KVSnapshot),
		branches: make(map[uint64]*CoWBranch),
	}, nil
}

func (s *Store) SnapshotPath(presetID string) string {
	return filepath.Join(s.dir, filepath.Base(presetID)+".kvbin")
}

// Save écrit un snapshot binaire *.kvbin sur NVMe et le met en cache RAM.
func (s *Store) Save(snap *KVSnapshot) (string, error) {
	if snap == nil || snap.PresetID == "" {
		return "", errors.New("embaumement: snapshot vide")
	}
	if snap.PrecisionBits == 0 {
		snap.PrecisionBits = 16
	}
	if snap.CreatedAtUnix == 0 {
		snap.CreatedAtUnix = time.Now().Unix()
	}

	path := s.SnapshotPath(snap.PresetID)
	f, err := os.Create(path)
	if err != nil {
		return "", err
	}
	defer f.Close()

	// Format binaire compact :
	// [magic:8][hash:32][token_count:4][precision:1][pad:3][created:8][gdn_len:4][kv_len:4][gdn][kv]
	hdr := make([]byte, 64)
	binary.LittleEndian.PutUint64(hdr[0:8], KVBinMagic)
	copy(hdr[8:40], snap.PromptHash[:])
	binary.LittleEndian.PutUint32(hdr[40:44], snap.TokenCount)
	hdr[44] = snap.PrecisionBits
	binary.LittleEndian.PutUint64(hdr[48:56], uint64(snap.CreatedAtUnix))
	binary.LittleEndian.PutUint32(hdr[56:60], uint32(len(snap.GDNStateBytes)))
	binary.LittleEndian.PutUint32(hdr[60:64], uint32(len(snap.KVCacheBytes)))

	if _, err := f.Write(hdr); err != nil {
		return "", err
	}
	if len(snap.GDNStateBytes) > 0 {
		if _, err := f.Write(snap.GDNStateBytes); err != nil {
			return "", err
		}
	}
	if len(snap.KVCacheBytes) > 0 {
		if _, err := f.Write(snap.KVCacheBytes); err != nil {
			return "", err
		}
	}

	s.mu.Lock()
	s.memCache[snap.PresetID] = snap
	s.mu.Unlock()
	return path, nil
}

// LoadOrCreate recharge un snapshot *.kvbin existant si le hash du system prompt correspond,
// sinon génère et persiste un nouveau snapshot KV/GDN.
func (s *Store) LoadOrCreate(presetID string, systemPrompt string, tokenCount uint32) (*KVSnapshot, bool, time.Duration, error) {
	t0 := time.Now()
	hash := sha256.Sum256([]byte(systemPrompt))

	s.mu.RLock()
	if cached, ok := s.memCache[presetID]; ok && cached.PromptHash == hash {
		s.mu.RUnlock()
		return cached, true, time.Since(t0), nil
	}
	s.mu.RUnlock()

	path := s.SnapshotPath(presetID)
	if data, err := os.ReadFile(path); err == nil && len(data) >= 64 {
		magic := binary.LittleEndian.Uint64(data[0:8])
		if magic == KVBinMagic {
			var fileHash [32]byte
			copy(fileHash[:], data[8:40])
			if fileHash == hash {
				tc := binary.LittleEndian.Uint32(data[40:44])
				prec := data[44]
				created := int64(binary.LittleEndian.Uint64(data[48:56]))
				gdnLen := binary.LittleEndian.Uint32(data[56:60])
				kvLen := binary.LittleEndian.Uint32(data[60:64])
				if uint64(64)+uint64(gdnLen)+uint64(kvLen) <= uint64(len(data)) {
					gdn := make([]byte, gdnLen)
					kv := make([]byte, kvLen)
					copy(gdn, data[64:64+gdnLen])
					copy(kv, data[64+gdnLen:64+gdnLen+kvLen])
					snap := &KVSnapshot{
						PresetID:      presetID,
						PromptHash:    fileHash,
						TokenCount:    tc,
						PrecisionBits: prec,
						GDNStateBytes: gdn,
						KVCacheBytes:  kv,
						CreatedAtUnix: created,
					}
					s.mu.Lock()
					s.memCache[presetID] = snap
					s.mu.Unlock()
					return snap, true, time.Since(t0), nil
				}
			}
		}
	}

	// Création d'un snapshot initial (état GDN récurrent + KV QSA)
	snap := &KVSnapshot{
		PresetID:      presetID,
		PromptHash:    hash,
		TokenCount:    tokenCount,
		PrecisionBits: 16,
		GDNStateBytes: make([]byte, 4096),
		KVCacheBytes:  make([]byte, int(tokenCount)*64+1024),
		CreatedAtUnix: time.Now().Unix(),
	}
	copy(snap.GDNStateBytes, hash[:])
	if _, err := s.Save(snap); err != nil {
		return nil, false, time.Since(t0), fmt.Errorf("save kvbin: %w", err)
	}
	return snap, false, time.Since(t0), nil
}

// ForkBranch crée un snapshot Copy-on-Write instantané (Section 12.2).
func (s *Store) ForkBranch(presetID string, parentBranchID uint64) (*CoWBranch, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	base, ok := s.memCache[presetID]
	if !ok {
		return nil, fmt.Errorf("embaumement: aucun état chargé pour %q", presetID)
	}
	id := s.nextBranchID.Add(1)
	s.forkCount.Add(1)
	b := &CoWBranch{
		BranchID:   id,
		ParentID:   parentBranchID,
		BaseState:  base,
		DeltaPages: make(map[uint32][]byte),
		CreatedAt:  time.Now(),
	}
	s.branches[id] = b
	return b, nil
}

// DecayPrecision réduit la précision d'un snapshot KV ancien (FP16 -> Q8 -> Q4, Section 12.5).
func (s *Store) DecayPrecision(presetID string) (uint8, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	snap, ok := s.memCache[presetID]
	if !ok {
		return 0, fmt.Errorf("embaumement: preset %q absent", presetID)
	}
	switch snap.PrecisionBits {
	case 16:
		snap.PrecisionBits = 8
		if len(snap.KVCacheBytes) > 512 {
			snap.KVCacheBytes = snap.KVCacheBytes[:len(snap.KVCacheBytes)/2]
		}
	case 8:
		snap.PrecisionBits = 4
		if len(snap.KVCacheBytes) > 256 {
			snap.KVCacheBytes = snap.KVCacheBytes[:len(snap.KVCacheBytes)/2]
		}
	}
	return snap.PrecisionBits, nil
}

func (s *Store) ForkCount() uint64 {
	return s.forkCount.Load()
}
