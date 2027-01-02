//go:build windows

package sillage

import (
	"encoding/binary"
	"errors"
	"syscall"
	"unsafe"
)

const (
	nvmeSectorAlign      = 4096
	winNoBufferingFlag   = 0x20000000
	winSequentialFlag    = 0x08000000
	winMemCommitReserve  = 0x3000
	winMemRelease        = 0x8000
	winPageReadWrite     = 0x04
)

var (
	k32              = syscall.NewLazyDLL("kernel32.dll")
	procVirtualAlloc = k32.NewProc("VirtualAlloc")
	procVirtualFree  = k32.NewProc("VirtualFree")
)

// OpenBakedDirect charge une archive .sillage via I/O NVMe non-bufferisé (FILE_FLAG_NO_BUFFERING)
// dans un tampon aligné sur 4096 octets (VirtualAlloc), évitant de polluer le cache de pages Windows.
func OpenBakedDirect(path string) (*BakedFile, error) {
	p16, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := syscall.CreateFile(
		p16,
		syscall.GENERIC_READ,
		syscall.FILE_SHARE_READ,
		nil,
		syscall.OPEN_EXISTING,
		winNoBufferingFlag|winSequentialFlag,
		0,
	)
	if err != nil {
		return nil, err
	}
	defer syscall.CloseHandle(h)

	var fi syscall.ByHandleFileInformation
	if err := syscall.GetFileInformationByHandle(h, &fi); err != nil {
		return nil, err
	}
	size := int((int64(fi.FileSizeHigh) << 32) | int64(fi.FileSizeLow))
	if size < bakedHeaderSize {
		return nil, errors.New("sillage: fichier baked trop court")
	}

	alignedSize := (size + nvmeSectorAlign - 1) &^ (nvmeSectorAlign - 1)
	addr, _, vErr := procVirtualAlloc.Call(0, uintptr(alignedSize), winMemCommitReserve, winPageReadWrite)
	if addr == 0 {
		return nil, vErr
	}
	raw := unsafe.Slice((*byte)(unsafe.Pointer(addr)), alignedSize)

	offset := 0
	for offset < size {
		chunk := alignedSize - offset
		if chunk > 4*1024*1024 {
			chunk = 4 * 1024 * 1024
		}
		var ov syscall.Overlapped
		ov.Offset = uint32(offset)
		ov.OffsetHigh = uint32(uint64(offset) >> 32)
		var nRead uint32
		if rErr := syscall.ReadFile(h, raw[offset:offset+chunk], &nRead, &ov); rErr != nil && nRead == 0 {
			_, _, _ = procVirtualFree.Call(addr, 0, winMemRelease)
			return nil, rErr
		}
		if nRead == 0 {
			break
		}
		offset += int(nRead)
	}

	mapped := raw[:size]
	if string(mapped[0:4]) != string(bakedMagic[:]) {
		_, _, _ = procVirtualFree.Call(addr, 0, winMemRelease)
		return nil, errors.New("sillage: magic invalide")
	}

	length := int(binary.LittleEndian.Uint64(mapped[8:16]))
	nTags := int(binary.LittleEndian.Uint32(mapped[16:20]))
	nMasks := int(binary.LittleEndian.Uint32(mapped[20:24]))
	nOffs := int(binary.LittleEndian.Uint32(mapped[24:28]))
	nVals := int(binary.LittleEndian.Uint32(mapped[28:32]))

	pos := bakedHeaderSize
	var tags []uint8
	if nTags > 0 {
		tags = mapped[pos : pos+nTags]
		pos += align64(nTags)
	}
	var masks []uint64
	if nMasks > 0 {
		masks = unsafe.Slice((*uint64)(unsafe.Pointer(&mapped[pos])), nMasks)
		pos += align64(nMasks * 8)
	}
	var offs []uint32
	if nOffs > 0 {
		offs = unsafe.Slice((*uint32)(unsafe.Pointer(&mapped[pos])), nOffs)
		pos += align64(nOffs * 4)
	}
	var vals []uint32
	if nVals > 0 {
		vals = unsafe.Slice((*uint32)(unsafe.Pointer(&mapped[pos])), nVals)
	}

	return &BakedFile{
		Poly: PolyArray{
			Length:  length,
			Tags:    tags,
			Masks:   masks,
			Offsets: offs,
			Values:  vals,
		},
		mapped: mapped,
		close: func() error {
			_, _, _ = procVirtualFree.Call(addr, 0, winMemRelease)
			return nil
		},
	}, nil
}
