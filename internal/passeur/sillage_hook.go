package passeur

import (
	"encoding/binary"
	"os"
	"sillage"
)

// AttachSillage connecte une implémentation externe de Sillage (KVRefiner / MoEStore)
// au Passeur d'Anubis sans couplage fort : Sillage reste un module autonome.
func (p *Passeur) AttachSillage(kv sillage.KVRefiner, moe sillage.MoEStore) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.sillageKV = kv
	p.sillageMoE = moe
}

// ResolveExpertSpan interroge le MoEStore Sillage pour obtenir une vue zéro-copie
// d'un expert MoE (retourne false si l'expert est vide/court-circuité ou non enregistré).
func (p *Passeur) ResolveExpertSpan(layerID, expertID uint32) (sillage.SpanView, uint64, bool) {
	p.mu.Lock()
	moe := p.sillageMoE
	p.mu.Unlock()
	if moe == nil {
		return sillage.SpanView{}, 0, false
	}
	span, mask, st := moe.GetExpertView(layerID, expertID)
	return span, mask, st == sillage.StatusOK
}

// SillageActive indique si une arène Sillage (KVRefiner / MoEStore) est branchée.
func (p *Passeur) SillageActive() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.sillageKV != nil || p.sillageMoE != nil
}

// SillageStats retourne le nombre d'opérations Sillage (Go + runtime C llama.dll) et les octets économisés.
func (p *Passeur) SillageStats() (ops uint64, savedBytes int64) {
	goOps := p.sillageOps.Load()
	if p.bridge != nil {
		dec, kv, moe, ok := p.bridge.SillageRuntimeStats()
		if ok {
			return goOps + dec + kv + moe, p.sillageSavedBytes.Load()
		}
	}
	return goOps, p.sillageSavedBytes.Load()
}

// ReleaseExpertSpan relâche l'épinglage d'un expert Sillage après transfert DMA.
func (p *Passeur) ReleaseExpertSpan(layerID, expertID uint32) {
	p.mu.Lock()
	moe := p.sillageMoE
	p.mu.Unlock()
	if moe != nil {
		moe.ReleaseExpert(layerID, expertID)
	}
}

// RefineSillageKV déplie les LSBs d'un bloc KV via Sillage dans dstL1 (aligné 64 octets).
func (p *Passeur) RefineSillageKV(layerID, tokenBlockIdx uint32, attentionMask uint64, dstL1 []byte) int {
	p.mu.Lock()
	kv := p.sillageKV
	p.mu.Unlock()
	if kv == nil {
		return sillage.StatusErrInvalid
	}
	return kv.RefineLSB(layerID, tokenBlockIdx, attentionMask, dstL1)
}

// BakeFileWithSillage encode un snapshot binaire (ex. KV/GDN .llama) en format .sillage
// polymorphe aligné 64 octets prêt pour mmap zéro-copie.
func BakeFileWithSillage(srcPath string) (rawBytes int, bakedBytes int, err error) {
	raw, err := os.ReadFile(srcPath)
	if err != nil {
		return 0, 0, err
	}
	rawBytes = len(raw)
	n := (rawBytes + 3) / 4
	vals := make([]uint32, n)
	for i := 0; i < rawBytes/4; i++ {
		vals[i] = binary.LittleEndian.Uint32(raw[i*4 : (i+1)*4])
	}
	if rem := rawBytes % 4; rem > 0 {
		var tail [4]byte
		copy(tail[:], raw[rawBytes-rem:])
		vals[n-1] = binary.LittleEndian.Uint32(tail[:])
	}

	pa := sillage.EncodePoly(vals)
	outPath := srcPath + ".sillage"
	f, err := os.Create(outPath)
	if err != nil {
		return rawBytes, 0, err
	}
	if err := sillage.WriteBaked(f, pa); err != nil {
		_ = f.Close()
		return rawBytes, 0, err
	}
	st, _ := f.Stat()
	_ = f.Close()
	if st != nil {
		bakedBytes = int(st.Size())
	}
	return rawBytes, bakedBytes, nil
}

// UnbakeFileWithSillage restaure un fichier binaire depuis son archive .sillage via Direct-IO NVMe.
func UnbakeFileWithSillage(bakedPath, dstPath string) error {
	bf, err := sillage.OpenBakedDirect(bakedPath)
	if err != nil {
		return err
	}
	defer bf.Close()

	n := bf.Poly.Length
	out := make([]byte, n*4)
	var zone [64]uint32
	for z := 0; z < len(bf.Poly.Offsets); z++ {
		bf.Poly.DecodeZone(z, &zone)
		base := z << 6
		limit := 64
		if base+limit > n {
			limit = n - base
		}
		for i := 0; i < limit; i++ {
			off := (base + i) * 4
			binary.LittleEndian.PutUint32(out[off:off+4], zone[i])
		}
	}
	return os.WriteFile(dstPath, out, 0o600)
}
