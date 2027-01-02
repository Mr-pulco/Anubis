//go:build !windows

package ecume

type NativeCompactor struct{}

func NewNativeCompactor(_ string) *NativeCompactor { return &NativeCompactor{} }
func (e *NativeCompactor) IsLoaded() bool           { return false }
func (e *NativeCompactor) Compact(_ []uint32, _ [][]uint32, _ []bool, _ uint32) ([]uint32, uint32, error) {
	return nil, 0, ErrNoBackend
}
