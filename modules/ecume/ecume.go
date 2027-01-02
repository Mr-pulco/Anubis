package ecume

import "errors"

var ErrNoBackend = errors.New("ecume: anubis_core.dll indisponible")

// ContextSpan correspond au layout C de TrameContextSpan (native/include/trame.h).
type ContextSpan struct {
	Tokens   *uint32
	TokenLen uint32
	Pinned   uint8
	_        [3]byte
}

// Compactor exécute la compaction BM25 en amont du prefill (ON_PREFILL_START).
type Compactor interface {
	Compact(queryTokens []uint32, spans [][]uint32, pinned []bool, tokenBudget uint32) (keepIndices []uint32, resultingTokens uint32, err error)
}
