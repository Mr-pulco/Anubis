package mire

// ContextSpan correspond au layout C de TrameContextSpan (native/include/trame.h).
type ContextSpan struct {
	Tokens   *uint32
	TokenLen uint32
	Pinned   uint8
	_        [3]byte
}

// EcumeCompactor exécute la compaction BM25 en amont du prefill (ON_PREFILL_START).
type EcumeCompactor interface {
	Compact(queryTokens []uint32, spans [][]uint32, pinned []bool, tokenBudget uint32) (keepIndices []uint32, resultingTokens uint32, err error)
}
