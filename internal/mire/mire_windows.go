//go:build windows

package mire

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"syscall"
	"unsafe"
)

// NativeEngine appelle anubis_mire_eval dans anubis_core.dll sans CGo.
type NativeEngine struct {
	dll      *syscall.LazyDLL
	procEval *syscall.LazyProc
	loaded   bool
}

func NewNativeEngine(dllPath string) *NativeEngine {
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
	e := &NativeEngine{
		dll:      dll,
		procEval: dll.NewProc("anubis_mire_eval"),
	}
	if err := dll.Load(); err == nil && e.procEval.Find() == nil {
		e.loaded = true
	}
	return e
}

func (e *NativeEngine) IsLoaded() bool {
	return e != nil && e.loaded
}

func (e *NativeEngine) Evaluate(balises []Balise, marginThreshold float32) (Result, error) {
	var out Result
	if e == nil || !e.loaded {
		out.TriggerAutoReg = true
		return out, ErrNoBackend
	}
	if len(balises) == 0 {
		out.TriggerAutoReg = true
		return out, ErrInvalidArg
	}
	milli := uint32(math.Round(float64(marginThreshold) * 1000.0))
	r1, _, _ := e.procEval.Call(
		uintptr(unsafe.Pointer(&balises[0])),
		uintptr(uint32(len(balises))),
		uintptr(milli),
		uintptr(unsafe.Pointer(&out)),
	)
	rc := int32(r1)
	switch rc {
	case 0:
		return out, nil
	case -1:
		return out, ErrInvalidArg
	case -2:
		return out, ErrEpochMismatch
	case -7:
		return out, ErrNoBackend
	default:
		return out, fmt.Errorf("mire: anubis_mire_eval code=%d", rc)
	}
}
