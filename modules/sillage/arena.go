package sillage

import (
	"sync"
	"sync/atomic"
	"unsafe"
)

// AlignedBuffer alloue un tampon aligné sur 64 octets (ligne de cache CPU / DMA).
func AlignedBuffer(sizeBytes int) ([]byte, unsafe.Pointer) {
	if sizeBytes <= 0 {
		return nil, nil
	}
	raw := make([]byte, sizeBytes+63)
	base := uintptr(unsafe.Pointer(&raw[0]))
	aligned := (base + 63) &^ uintptr(63)
	offset := int(aligned - base)
	return raw[offset : offset+sizeBytes], unsafe.Pointer(&raw[offset])
}

func isAligned64(p unsafe.Pointer) bool {
	return p != nil && (uintptr(p)&63) == 0
}

type kvKey struct {
	layer uint32
	block uint32
}

type kvEntry struct {
	msb  SpanView
	lsb  []byte
	mode uint8
}

type moeKey struct {
	layer  uint32
	expert uint32
}

type moeEntry struct {
	view SpanView
	mask uint64
	pins atomic.Int32
}

// Arena est une implémentation Go zéro-copie de KVRefiner et MoEStore,
// utilisable directement par Anubis ou toute autre application.
type Arena struct {
	mu  sync.RWMutex
	kv  map[kvKey]*kvEntry
	moe map[moeKey]*moeEntry
}

// NewArena crée une arène Sillage prête pour l'enregistrement de blocs KV et d'experts MoE.
func NewArena() *Arena {
	return &Arena{
		kv:  make(map[kvKey]*kvEntry, 256),
		moe: make(map[moeKey]*moeEntry, 256),
	}
}

// RegisterKVBlock enregistre un bloc KV découpé en plans MSB/LSB (pointeurs alignés 64 octets).
func (a *Arena) RegisterKVBlock(layerID, tokenBlockIdx uint32, msbAligned64, lsbAligned64 []byte, mode uint8) int {
	var msbPtr unsafe.Pointer
	if len(msbAligned64) > 0 {
		msbPtr = unsafe.Pointer(&msbAligned64[0])
		if !isAligned64(msbPtr) {
			return StatusErrAlign
		}
	}
	if len(lsbAligned64) > 0 && !isAligned64(unsafe.Pointer(&lsbAligned64[0])) {
		return StatusErrAlign
	}
	a.mu.Lock()
	a.kv[kvKey{layer: layerID, block: tokenBlockIdx}] = &kvEntry{
		msb: SpanView{
			Ptr:       msbPtr,
			LenBytes:  uint32(len(msbAligned64)),
			Mode:      mode,
			Precision: 0,
		},
		lsb:  lsbAligned64,
		mode: mode,
	}
	a.mu.Unlock()
	return StatusOK
}

// AcquireMSB retourne la vue zéro-copie sur les MSBs sans allocation.
func (a *Arena) AcquireMSB(layerID, tokenBlockIdx uint32) (SpanView, int) {
	a.mu.RLock()
	e := a.kv[kvKey{layer: layerID, block: tokenBlockIdx}]
	a.mu.RUnlock()
	if e == nil {
		return SpanView{}, StatusErrInvalid
	}
	if e.mode == ModeEmpty || e.msb.Ptr == nil || e.msb.LenBytes == 0 {
		return SpanView{Mode: ModeEmpty}, StatusEmpty
	}
	return e.msb, StatusOK
}

// RefineLSB déplie uniquement les sous-blocs LSB sélectionnés par attentionMask dans dstL1 (aligné 64 octets).
func (a *Arena) RefineLSB(layerID, tokenBlockIdx uint32, attentionMask uint64, dstL1 []byte) int {
	if len(dstL1) == 0 || !isAligned64(unsafe.Pointer(&dstL1[0])) {
		return StatusErrAlign
	}
	if attentionMask == 0 {
		return StatusEmpty
	}
	a.mu.RLock()
	e := a.kv[kvKey{layer: layerID, block: tokenBlockIdx}]
	a.mu.RUnlock()
	if e == nil {
		return StatusErrInvalid
	}
	if len(e.lsb) == 0 {
		return StatusEmpty
	}
	laneBytes := len(e.lsb) >> 6
	if laneBytes == 0 {
		copy(dstL1, e.lsb)
		return StatusOK
	}
	n := min(len(dstL1), len(e.lsb))
	m := attentionMask
	for m != 0 {
		bit := trailingZeros64(m)
		off := bit * laneBytes
		if off+laneBytes <= n {
			copy(dstL1[off:off+laneBytes], e.lsb[off:off+laneBytes])
		}
		m &= m - 1
	}
	return StatusOK
}

func trailingZeros64(x uint64) int {
	if x == 0 {
		return 64
	}
	n := 0
	if (x & 0xFFFFFFFF) == 0 {
		n += 32
		x >>= 32
	}
	if (x & 0xFFFF) == 0 {
		n += 16
		x >>= 16
	}
	if (x & 0xFF) == 0 {
		n += 8
		x >>= 8
	}
	if (x & 0xF) == 0 {
		n += 4
		x >>= 4
	}
	if (x & 0x3) == 0 {
		n += 2
		x >>= 2
	}
	if (x & 0x1) == 0 {
		n++
	}
	return n
}

// RegisterExpert enregistre un expert MoE avec son masque de sous-blocs et son payload aligné 64 octets.
func (a *Arena) RegisterExpert(layerID, expertID uint32, mask uint64, payloadAligned64 []byte, mode uint8) int {
	var ptr unsafe.Pointer
	if len(payloadAligned64) > 0 {
		ptr = unsafe.Pointer(&payloadAligned64[0])
		if !isAligned64(ptr) {
			return StatusErrAlign
		}
	}
	k := moeKey{layer: layerID, expert: expertID}
	a.mu.Lock()
	if cur, ok := a.moe[k]; ok && cur.pins.Load() > 0 {
		a.mu.Unlock()
		return StatusErrInvalid // Interdit d'écraser un expert épinglé
	}
	a.moe[k] = &moeEntry{
		view: SpanView{
			Ptr:       ptr,
			LenBytes:  uint32(len(payloadAligned64)),
			Mode:      mode,
			Precision: 1,
		},
		mask: mask,
	}
	a.mu.Unlock()
	return StatusOK
}

// GetExpertView retourne la vue zéro-copie de l'expert et incrémente son compteur d'épinglage.
func (a *Arena) GetExpertView(layerID, expertID uint32) (SpanView, uint64, int) {
	a.mu.RLock()
	e := a.moe[moeKey{layer: layerID, expert: expertID}]
	a.mu.RUnlock()
	if e == nil {
		return SpanView{}, 0, StatusErrInvalid
	}
	e.pins.Add(1)
	if e.view.Mode == ModeEmpty || e.mask == 0 {
		return e.view, e.mask, StatusEmpty
	}
	return e.view, e.mask, StatusOK
}

// ReleaseExpert décrémente le compteur d'épinglage de l'expert après transfert DMA.
func (a *Arena) ReleaseExpert(layerID, expertID uint32) {
	a.mu.RLock()
	e := a.moe[moeKey{layer: layerID, expert: expertID}]
	a.mu.RUnlock()
	if e != nil && e.pins.Load() > 0 {
		e.pins.Add(-1)
	}
}
