package sillage

import "unsafe"

// Codes de statut alignés sur sillage_status_t (sillage_bridge.h).
const (
	StatusOK         = 0
	StatusErrOOM     = -1
	StatusErrAlign   = -2
	StatusErrInvalid = -3
	StatusEmpty      = 1
)

// Modes polymorphes d'une zone de 64 éléments (sillage_mode_t).
const (
	ModeEmpty  uint8 = 0 // 00 : rien à lire
	ModeSparse uint8 = 1 // 01 : bitmask 64 bits + POPCNT
	ModeRaw    uint8 = 2 // 10 : données brutes denses
	ModeRun    uint8 = 3 // 11 : valeur constante unique
)

// SpanView est le miroir Go d'une vue zéro-copie retournée par sillage_bridge.
type SpanView struct {
	Ptr       unsafe.Pointer
	LenBytes  uint32
	Stride    uint16
	Mode      uint8
	Precision uint8
}

// AsBytes expose la zone mémoire sous forme de []byte sans aucune copie ni allocation.
// Le slice retourné reste valide tant que l'arène Sillage n'est pas libérée.
func (s SpanView) AsBytes() []byte {
	if s.Ptr == nil || s.LenBytes == 0 {
		return nil
	}
	return unsafe.Slice((*byte)(s.Ptr), s.LenBytes)
}

// AsFloat32 permet au moteur appelant de lire directement un bloc KV ou d'expert déplié.
func (s SpanView) AsFloat32() []float32 {
	if s.Ptr == nil || s.LenBytes < 4 {
		return nil
	}
	return unsafe.Slice((*float32)(s.Ptr), s.LenBytes/4)
}

// KVRefiner définit le contrat zéro-copie appelé sur le chemin critique de l'attention.
type KVRefiner interface {
	AcquireMSB(layerID, tokenBlockIdx uint32) (SpanView, int)
	RefineLSB(layerID, tokenBlockIdx uint32, attentionMask uint64, dstL1 []byte) int
}

// MoEStore définit le contrat zéro-copie utilisé pour le préchauffage et le swap d'experts MoE.
type MoEStore interface {
	GetExpertView(layerID, expertID uint32) (SpanView, uint64, int)
	ReleaseExpert(layerID, expertID uint32)
}
