package passeur

import (
	"container/list"
	"sync"
)

// HotExpertCache implémente un cache adaptatif fréquence + récence (SLRU/LFU)
// pour les experts MoE chauds dans le budget VRAM disponible sans provoquer de spill WDDM.
type HotExpertCache struct {
	mu           sync.Mutex
	capacity     int
	minFreeVRAM  uint64
	entries      map[uint64]*list.Element
	lru          *list.List
	hits         uint64
	misses       uint64
	evictions    uint64
}

type hotExpertEntry struct {
	key       uint64
	layerID   uint32
	expertID  uint32
	freq      uint32
	sizeBytes uint32
}

// NewHotExpertCache crée un cache d'experts chauds borné à capacity entrées,
// avec une marge minimale de sécurité VRAM (par défaut 512 Mo pour éviter le spill WDDM).
func NewHotExpertCache(capacity int, minFreeVRAMBytes uint64) *HotExpertCache {
	if capacity <= 0 {
		capacity = 96
	}
	if minFreeVRAMBytes == 0 {
		minFreeVRAMBytes = 512 * 1024 * 1024
	}
	return &HotExpertCache{
		capacity:    capacity,
		minFreeVRAM: minFreeVRAMBytes,
		entries:     make(map[uint64]*list.Element, capacity),
		lru:         list.New(),
	}
}

func expertCacheKey(layerID, expertID uint32) uint64 {
	return (uint64(layerID) << 32) | uint64(expertID)
}

// Touch enregistre l'accès à un expert et retourne true s'il était déjà résident (hit).
func (c *HotExpertCache) Touch(layerID, expertID, sizeBytes uint32, freeVRAMBytes uint64) bool {
	c.mu.Lock()
	defer c.mu.Unlock()

	k := expertCacheKey(layerID, expertID)
	if el, ok := c.entries[k]; ok {
		ent := el.Value.(*hotExpertEntry)
		ent.freq++
		c.lru.MoveToFront(el)
		c.hits++
		return true
	}

	c.misses++
	// Protection anti-spill WDDM : si la VRAM libre passe sous le seuil de sécurité,
	// on n'alloue pas de nouvel expert en VRAM.
	if freeVRAMBytes > 0 && freeVRAMBytes < c.minFreeVRAM {
		return false
	}

	if c.lru.Len() >= c.capacity {
		tail := c.lru.Back()
		if tail != nil {
			ev := c.lru.Remove(tail).(*hotExpertEntry)
			delete(c.entries, ev.key)
			c.evictions++
		}
	}

	ent := &hotExpertEntry{
		key:       k,
		layerID:   layerID,
		expertID:  expertID,
		freq:      1,
		sizeBytes: sizeBytes,
	}
	el := c.lru.PushFront(ent)
	c.entries[k] = el
	return false
}

// Stats retourne (hits, misses, evictions, residentCount).
func (c *HotExpertCache) Stats() (hits, misses, evictions uint64, resident int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.hits, c.misses, c.evictions, c.lru.Len()
}
