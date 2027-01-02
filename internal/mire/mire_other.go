//go:build !windows

package mire

type NativeEngine struct{}

func NewNativeEngine(_ string) *NativeEngine { return &NativeEngine{} }
func (e *NativeEngine) IsLoaded() bool       { return false }
func (e *NativeEngine) Evaluate(_ []Balise, _ float32) (Result, error) {
	return Result{TriggerAutoReg: true}, ErrNoBackend
}
