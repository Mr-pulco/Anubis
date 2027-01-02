//go:build windows

package sillage

import (
	"os"
	"syscall"
	"unsafe"
)

func mmapReadOnly(f *os.File, size int) ([]byte, func() error, error) {
	hMap, err := syscall.CreateFileMapping(syscall.Handle(f.Fd()), nil, syscall.PAGE_READONLY, 0, uint32(size), nil)
	if err != nil {
		return nil, nil, err
	}
	addr, err := syscall.MapViewOfFile(hMap, syscall.FILE_MAP_READ, 0, 0, uintptr(size))
	_ = syscall.CloseHandle(hMap)
	if err != nil {
		return nil, nil, err
	}
	ptr := *(*unsafe.Pointer)(unsafe.Pointer(&addr))
	data := unsafe.Slice((*byte)(ptr), size)
	return data, func() error {
		return syscall.UnmapViewOfFile(addr)
	}, nil
}
