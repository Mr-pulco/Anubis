//go:build !windows

package stt

import "errors"

type NativeRecorder struct{}

func NewNativeRecorder() *NativeRecorder { return &NativeRecorder{} }
func (r *NativeRecorder) Start() error   { return errors.New("capture native uniquement sous Windows") }
func (r *NativeRecorder) Stop() ([]byte, float64, error) {
	return nil, 0, errors.New("capture native uniquement sous Windows")
}
