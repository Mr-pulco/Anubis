//go:build !windows

package server

import "errors"

type widgetProc struct{}

func newWidgetProc() *widgetProc          { return &widgetProc{} }
func (w *widgetProc) Launch(string) error { return errors.New("widget bureau uniquement sous Windows") }
func (w *widgetProc) IsRunning() bool     { return false }
func (w *widgetProc) Close()              {}
