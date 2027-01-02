//go:build !windows

package mire

type NativeEcume struct{}

func NewNativeEcume(_ string) *NativeEcume { return &NativeEcume{} }
func (e *NativeEcume) IsLoaded() bool       { return false }
func (e *NativeEcume) Compact(_ []uint32, _ [][]uint32, _ []bool, _ uint32) ([]uint32, uint32, error) {
	return nil, 0, ErrNoBackend
}
