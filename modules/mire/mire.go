package mire

import (
	"errors"
	"math"
)

type BaliseKind uint32

const (
	StaticID    BaliseKind = 0
	DynamicSpan BaliseKind = 1
	Fallback    BaliseKind = 2
)

type Balise struct {
	ID      uint32
	Kind    BaliseKind
	TokenID uint32
	Start   uint32
	End     uint32
}

type Result struct {
	SelectedID         uint32
	Top1Prob           float32
	Top2Prob           float32
	Margin             float32
	TriggerAutoReg     bool
	RetryEpochMismatch bool
	_                  uint16
}

type FrameView struct {
	Logits  []float32
	KvEpoch uint64
}

type Engine interface {
	Evaluate(balises []Balise, marginThreshold float32) (Result, error)
}

var (
	ErrInvalidArg    = errors.New("mire: paramètre invalide")
	ErrEpochMismatch = errors.New("mire: conflit d'époque kv_epoch")
	ErrNoBackend     = errors.New("mire: backend llama inactif ou logits indisponibles")
)

func EvalLogits(frame FrameView, balises []Balise, marginThreshold float32) (Result, error) {
	var out Result
	if len(balises) == 0 || len(frame.Logits) == 0 {
		out.TriggerAutoReg = true
		return out, ErrInvalidArg
	}
	if frame.KvEpoch&1 != 0 {
		out.RetryEpochMismatch = true
		out.TriggerAutoReg = true
		return out, ErrEpochMismatch
	}

	scores := make([]float64, len(balises))
	valid := make([]bool, len(balises))
	maxScore := -math.MaxFloat64
	validCount := 0

	for i, b := range balises {
		if b.Kind == StaticID || b.Kind == Fallback {
			if int(b.TokenID) < len(frame.Logits) {
				s := float64(frame.Logits[b.TokenID])
				scores[i] = s
				valid[i] = true
				if s > maxScore {
					maxScore = s
				}
				validCount++
			}
		}
	}
	if validCount == 0 {
		out.TriggerAutoReg = true
		return out, ErrNoBackend
	}

	exps := make([]float64, len(balises))
	sumExp := 0.0
	for i := range balises {
		if !valid[i] {
			continue
		}
		e := math.Exp(scores[i] - maxScore)
		exps[i] = e
		sumExp += e
	}
	if sumExp <= 0 {
		out.TriggerAutoReg = true
		return out, ErrInvalidArg
	}

	top1Idx := 0
	top1P := -1.0
	top2P := 0.0
	for i := range balises {
		if !valid[i] {
			continue
		}
		p := exps[i] / sumExp
		if p > top1P {
			if top1P >= 0 {
				top2P = top1P
			}
			top1P = p
			top1Idx = i
		} else if p > top2P {
			top2P = p
		}
	}

	out.SelectedID = balises[top1Idx].ID
	out.Top1Prob = float32(top1P)
	out.Top2Prob = float32(top2P)
	out.Margin = float32(top1P - top2P)
	out.TriggerAutoReg = out.Margin < marginThreshold || balises[top1Idx].Kind == Fallback
	return out, nil
}
