//go:build windows

package passeur

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"syscall"
	"unsafe"
)

const (
	nvmeSectorSize          = 4096
	winFileFlagNoBuffering  = 0x20000000
	winFileFlagSequential   = 0x08000000
	winMemCommitReserve     = 0x3000
	winMemRelease           = 0x8000
	winPageReadWrite        = 0x04
	winFileShareRead        = 0x00000001
	winOpenExisting         = 3
	winGenericRead          = 0x80000000
)

var (
	kernel32DLL              = syscall.NewLazyDLL("kernel32.dll")
	procGlobalMemoryStatusEx = kernel32DLL.NewProc("GlobalMemoryStatusEx")
	procVirtualAlloc         = kernel32DLL.NewProc("VirtualAlloc")
	procVirtualFree          = kernel32DLL.NewProc("VirtualFree")
)

type memoryStatusEx struct {
	dwLength                uint32
	dwMemoryLoad            uint32
	ullTotalPhys            uint64
	ullAvailPhys            uint64
	ullTotalPageFile        uint64
	ullAvailPageFile        uint64
	ullTotalVirtual         uint64
	ullAvailVirtual         uint64
	ullAvailExtendedVirtual uint64
}

// AvailableRAMBytes retourne la RAM physique libre actuelle sous Windows.
func AvailableRAMBytes() uint64 {
	var st memoryStatusEx
	st.dwLength = uint32(unsafe.Sizeof(st))
	r, _, _ := procGlobalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&st)))
	if r == 0 {
		return 0
	}
	return st.ullAvailPhys
}

// TotalGGUFSizeBytes calcule la taille totale d'un modèle GGUF (incluant tous ses shards).
func TotalGGUFSizeBytes(modelPath string) int64 {
	st, err := os.Stat(modelPath)
	if err != nil {
		return 0
	}
	re := regexp.MustCompile(`-(\d{5})-of-(\d{5})\.gguf$`)
	if !re.MatchString(modelPath) {
		return st.Size()
	}
	prefix := re.ReplaceAllString(modelPath, "")
	matches, err := filepath.Glob(prefix + "-*-of-*.gguf")
	if err != nil || len(matches) == 0 {
		return st.Size()
	}
	var total int64
	for _, m := range matches {
		if fst, fErr := os.Stat(m); fErr == nil {
			total += fst.Size()
		}
	}
	return total
}

// ShouldUseDirectIO active FILE_FLAG_NO_BUFFERING si demandé explicitement ou si le modèle
// dépasse 80 % de la RAM physique libre (évite la saturation du cache de pages Windows).
func ShouldUseDirectIO(modelPath string, forceDirectIO bool) (useDirect bool, modelBytes int64, availRAM uint64) {
	modelBytes = TotalGGUFSizeBytes(modelPath)
	availRAM = AvailableRAMBytes()
	if forceDirectIO {
		return true, modelBytes, availRAM
	}
	if availRAM > 0 && modelBytes > 0 && uint64(modelBytes) > (availRAM*80)/100 {
		return true, modelBytes, availRAM
	}
	return false, modelBytes, availRAM
}

// DirectNVMeReader lit un fichier GGUF ou .sillage en I/O direct non-bufferisé (FILE_FLAG_NO_BUFFERING)
// avec tampon aligné sur 4096 octets (taille de secteur NVMe).
type DirectNVMeReader struct {
	handle  syscall.Handle
	size    int64
	buf     []byte
	bufBase uintptr
}

// OpenDirectNVMe ouvre path avec FILE_FLAG_NO_BUFFERING | FILE_FLAG_SEQUENTIAL_SCAN.
func OpenDirectNVMe(path string, bufferBytes int) (*DirectNVMeReader, error) {
	if bufferBytes < nvmeSectorSize {
		bufferBytes = 1024 * 1024 // 1 Mo par défaut
	}
	bufferBytes = (bufferBytes + nvmeSectorSize - 1) &^ (nvmeSectorSize - 1)

	p16, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := syscall.CreateFile(
		p16,
		winGenericRead,
		winFileShareRead,
		nil,
		winOpenExisting,
		winFileFlagNoBuffering|winFileFlagSequential,
		0,
	)
	if err != nil {
		return nil, fmt.Errorf("direct_io CreateFile(%s): %w", path, err)
	}

	var fi syscall.ByHandleFileInformation
	if err := syscall.GetFileInformationByHandle(h, &fi); err != nil {
		_ = syscall.CloseHandle(h)
		return nil, err
	}
	fsize := (int64(fi.FileSizeHigh) << 32) | int64(fi.FileSizeLow)

	addr, _, vErr := procVirtualAlloc.Call(0, uintptr(bufferBytes), winMemCommitReserve, winPageReadWrite)
	if addr == 0 {
		_ = syscall.CloseHandle(h)
		return nil, fmt.Errorf("direct_io VirtualAlloc(%d): %w", bufferBytes, vErr)
	}
	buf := unsafe.Slice((*byte)(unsafe.Pointer(addr)), bufferBytes)
	return &DirectNVMeReader{
		handle:  h,
		size:    fsize,
		buf:     buf,
		bufBase: addr,
	}, nil
}

// ReadAtAligned lit len(dst) octets à l'offset donné en alignant l'I/O disque sur 4096 octets.
func (r *DirectNVMeReader) ReadAtAligned(dst []byte, offset int64) (int, error) {
	if r == nil || r.handle == 0 || offset < 0 || offset >= r.size || len(dst) == 0 {
		return 0, nil
	}
	want := len(dst)
	if offset+int64(want) > r.size {
		want = int(r.size - offset)
	}
	copied := 0
	for copied < want {
		curOff := offset + int64(copied)
		alignedOff := curOff &^ int64(nvmeSectorSize-1)
		headSkip := int(curOff - alignedOff)

		need := want - copied + headSkip
		alignedRead := (need + nvmeSectorSize - 1) &^ (nvmeSectorSize - 1)
		if alignedRead > len(r.buf) {
			alignedRead = len(r.buf)
		}

		var ov syscall.Overlapped
		ov.Offset = uint32(alignedOff)
		ov.OffsetHigh = uint32(alignedOff >> 32)

		var nRead uint32
		err := syscall.ReadFile(r.handle, r.buf[:alignedRead], &nRead, &ov)
		if err != nil && nRead == 0 {
			return copied, err
		}
		if int(nRead) <= headSkip {
			break
		}
		avail := int(nRead) - headSkip
		take := min(avail, want-copied)
		copy(dst[copied:copied+take], r.buf[headSkip:headSkip+take])
		copied += take
		if int(nRead) < alignedRead {
			break
		}
	}
	return copied, nil
}

// Close libère le buffer VirtualAlloc et le handle NVMe.
func (r *DirectNVMeReader) Close() error {
	if r == nil {
		return nil
	}
	if r.bufBase != 0 {
		_, _, _ = procVirtualFree.Call(r.bufBase, 0, winMemRelease)
		r.bufBase = 0
		r.buf = nil
	}
	if r.handle != 0 {
		err := syscall.CloseHandle(r.handle)
		r.handle = 0
		return err
	}
	return nil
}
