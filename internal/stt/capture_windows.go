//go:build windows

package stt

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"sync"
	"syscall"
	"unsafe"
)

var (
	winmm                 = syscall.NewLazyDLL("winmm.dll")
	procWaveInGetNumDevs  = winmm.NewProc("waveInGetNumDevs")
	procWaveInOpen        = winmm.NewProc("waveInOpen")
	procWaveInClose       = winmm.NewProc("waveInClose")
	procWaveInPrepareHdr  = winmm.NewProc("waveInPrepareHeader")
	procWaveInUnprepare   = winmm.NewProc("waveInUnprepareHeader")
	procWaveInAddBuffer   = winmm.NewProc("waveInAddBuffer")
	procWaveInStart       = winmm.NewProc("waveInStart")
	procWaveInStop        = winmm.NewProc("waveInStop")
	procWaveInReset       = winmm.NewProc("waveInReset")
)

type waveFormatEx struct {
	WFormatTag      uint16
	NChannels       uint16
	NSamplesPerSec  uint32
	NAvgBytesPerSec uint32
	NBlockAlign     uint16
	WBitsPerSample  uint16
	CbSize          uint16
}

type waveHdr struct {
	LpData          uintptr
	DwBufferLength  uint32
	DwBytesRecorded uint32
	DwUser          uintptr
	DwFlags         uint32
	DwLoops         uint32
	LpNext          uintptr
	Reserved        uintptr
}

// NativeRecorder capture l'audio directement depuis le micro Windows (16 kHz mono 16-bit).
type NativeRecorder struct {
	mu     sync.Mutex
	active bool
	hwi    uintptr
	buf    []byte
	hdr    waveHdr
}

func NewNativeRecorder() *NativeRecorder {
	return &NativeRecorder{}
}

// Start démarre la capture micro Windows (jusqu'à 30 secondes).
func (r *NativeRecorder) Start() error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.active {
		return nil
	}
	nDevs, _, _ := procWaveInGetNumDevs.Call()
	if nDevs == 0 {
		return errors.New("aucun microphone détecté par Windows")
	}

	wfx := waveFormatEx{
		WFormatTag:      1, // WAVE_FORMAT_PCM
		NChannels:       1,
		NSamplesPerSec:  16000,
		NAvgBytesPerSec: 32000,
		NBlockAlign:     2,
		WBitsPerSample:  16,
		CbSize:          0,
	}

	const waveMapper = ^uintptr(0) // WAVE_MAPPER = (UINT)-1
	var hwi uintptr
	ret, _, _ := procWaveInOpen.Call(
		uintptr(unsafe.Pointer(&hwi)),
		waveMapper,
		uintptr(unsafe.Pointer(&wfx)),
		0, 0, 0,
	)
	if ret != 0 {
		return fmt.Errorf("waveInOpen erreur %d", ret)
	}

	const maxBytes = 16000 * 2 * 30 // 30s à 16kHz 16-bit mono
	r.buf = make([]byte, maxBytes)
	r.hdr = waveHdr{
		LpData:         uintptr(unsafe.Pointer(&r.buf[0])),
		DwBufferLength: uint32(len(r.buf)),
	}

	if ret, _, _ := procWaveInPrepareHdr.Call(hwi, uintptr(unsafe.Pointer(&r.hdr)), unsafe.Sizeof(r.hdr)); ret != 0 {
		_, _, _ = procWaveInClose.Call(hwi)
		return fmt.Errorf("waveInPrepareHeader erreur %d", ret)
	}
	if ret, _, _ := procWaveInAddBuffer.Call(hwi, uintptr(unsafe.Pointer(&r.hdr)), unsafe.Sizeof(r.hdr)); ret != 0 {
		_, _, _ = procWaveInUnprepare.Call(hwi, uintptr(unsafe.Pointer(&r.hdr)), unsafe.Sizeof(r.hdr))
		_, _, _ = procWaveInClose.Call(hwi)
		return fmt.Errorf("waveInAddBuffer erreur %d", ret)
	}
	if ret, _, _ := procWaveInStart.Call(hwi); ret != 0 {
		_, _, _ = procWaveInUnprepare.Call(hwi, uintptr(unsafe.Pointer(&r.hdr)), unsafe.Sizeof(r.hdr))
		_, _, _ = procWaveInClose.Call(hwi)
		return fmt.Errorf("waveInStart erreur %d", ret)
	}

	r.hwi = hwi
	r.active = true
	return nil
}

// Stop arrête la capture et retourne le WAV 16 kHz mono + le niveau crête normalisé [0..1].
func (r *NativeRecorder) Stop() ([]byte, float64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if !r.active {
		return nil, 0, errors.New("capture non active")
	}
	hwi := r.hwi
	r.active = false

	_, _, _ = procWaveInStop.Call(hwi)
	_, _, _ = procWaveInReset.Call(hwi)
	_, _, _ = procWaveInUnprepare.Call(hwi, uintptr(unsafe.Pointer(&r.hdr)), unsafe.Sizeof(r.hdr))
	_, _, _ = procWaveInClose.Call(hwi)

	recorded := int(r.hdr.DwBytesRecorded)
	if recorded <= 0 || recorded > len(r.buf) {
		return nil, 0, errors.New("aucune donnée audio enregistrée")
	}
	pcm := r.buf[:recorded]

	var peakInt int16
	for i := 0; i+1 < len(pcm); i += 2 {
		v := int16(binary.LittleEndian.Uint16(pcm[i : i+2]))
		if v < 0 {
			if v == -32768 {
				v = 32767
			} else {
				v = -v
			}
		}
		if v > peakInt {
			peakInt = v
		}
	}
	peak := float64(peakInt) / 32768.0

	var wav bytes.Buffer
	wav.Grow(44 + len(pcm))
	wav.WriteString("RIFF")
	_ = binary.Write(&wav, binary.LittleEndian, uint32(36+len(pcm)))
	wav.WriteString("WAVEfmt ")
	_ = binary.Write(&wav, binary.LittleEndian, uint32(16))
	_ = binary.Write(&wav, binary.LittleEndian, uint16(1))
	_ = binary.Write(&wav, binary.LittleEndian, uint16(1))
	_ = binary.Write(&wav, binary.LittleEndian, uint32(16000))
	_ = binary.Write(&wav, binary.LittleEndian, uint32(32000))
	_ = binary.Write(&wav, binary.LittleEndian, uint16(2))
	_ = binary.Write(&wav, binary.LittleEndian, uint16(16))
	wav.WriteString("data")
	_ = binary.Write(&wav, binary.LittleEndian, uint32(len(pcm)))
	wav.Write(pcm)

	r.buf = nil
	return wav.Bytes(), peak, nil
}
