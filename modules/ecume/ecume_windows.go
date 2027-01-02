//go:build windows

package ecume

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"
)

// NativeCompactor appelle anubis_ecume_compact dans anubis_core.dll sans CGo.
type NativeCompactor struct {
	dll         *syscall.LazyDLL
	procCompact *syscall.LazyProc
	loaded      bool
}

func NewNativeCompactor(dllPath string) *NativeCompactor {
	if dllPath == "" {
		if exe, err := os.Executable(); err == nil {
			cand := filepath.Join(filepath.Dir(exe), "anubis_core.dll")
			if _, stErr := os.Stat(cand); stErr == nil {
				dllPath = cand
			}
		}
		if dllPath == "" {
			dllPath = "anubis_core.dll"
		}
	}
	dll := syscall.NewLazyDLL(dllPath)
	e := &NativeCompactor{
		dll:         dll,
		procCompact: dll.NewProc("anubis_ecume_compact"),
	}
	if err := dll.Load(); err == nil && e.procCompact.Find() == nil {
		e.loaded = true
	}
	return e
}

func (e *NativeCompactor) IsLoaded() bool {
	return e != nil && e.loaded
}

func (e *NativeCompactor) Compact(queryTokens []uint32, spans [][]uint32, pinned []bool, tokenBudget uint32) ([]uint32, uint32, error) {
	if e == nil || !e.loaded {
		return nil, 0, ErrNoBackend
	}
	if len(spans) == 0 {
		return nil, 0, nil
	}

	var pinner runtime.Pinner
	defer pinner.Unpin()

	cSpans := make([]ContextSpan, len(spans))
	for i, sp := range spans {
		var ptr *uint32
		if len(sp) > 0 {
			pinner.Pin(&sp[0])
			ptr = &sp[0]
		}
		var pin uint8
		if i < len(pinned) && pinned[i] {
			pin = 1
		}
		cSpans[i] = ContextSpan{
			Tokens:   ptr,
			TokenLen: uint32(len(sp)),
			Pinned:   pin,
		}
	}
	pinner.Pin(&cSpans[0])

	var qPtr *uint32
	if len(queryTokens) > 0 {
		pinner.Pin(&queryTokens[0])
		qPtr = &queryTokens[0]
	}

	keepBuf := make([]uint32, len(spans))
	pinner.Pin(&keepBuf[0])

	var numKept uint32
	var resultingTokens uint32
	pinner.Pin(&numKept)
	pinner.Pin(&resultingTokens)

	r1, _, _ := e.procCompact.Call(
		uintptr(unsafe.Pointer(qPtr)),
		uintptr(uint32(len(queryTokens))),
		uintptr(unsafe.Pointer(&cSpans[0])),
		uintptr(uint32(len(cSpans))),
		uintptr(tokenBudget),
		uintptr(unsafe.Pointer(&keepBuf[0])),
		uintptr(unsafe.Pointer(&numKept)),
		uintptr(unsafe.Pointer(&resultingTokens)),
	)
	if int32(r1) != 0 {
		return nil, 0, fmt.Errorf("ecume: anubis_ecume_compact code=%d", int32(r1))
	}
	return keepBuf[:numKept], resultingTokens, nil
}
