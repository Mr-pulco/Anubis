package passeur

import "sillage"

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
