package sillage

import (
	"encoding/binary"
	"errors"
	"io"
	"os"
	"unsafe"
)

var bakedMagic = [4]byte{'S', 'I', 'L', '1'}

const bakedHeaderSize = 64 // En-tête aligné sur une ligne de cache (64 octets)

func align64(n int) int {
	return (n + 63) &^ 63
}

// WriteBaked sérialise un PolyArray dans un format binaire aligné sur 64 octets,
// prêt à être mappé directement (mmap) sans désérialisation coûteuse.
func WriteBaked(w io.Writer, pa PolyArray) error {
	var hdr [bakedHeaderSize]byte
	copy(hdr[0:4], bakedMagic[:])
	binary.LittleEndian.PutUint64(hdr[8:16], uint64(pa.Length))
	binary.LittleEndian.PutUint32(hdr[16:20], uint32(len(pa.Tags)))
	binary.LittleEndian.PutUint32(hdr[20:24], uint32(len(pa.Masks)))
	binary.LittleEndian.PutUint32(hdr[24:28], uint32(len(pa.Offsets)))
	binary.LittleEndian.PutUint32(hdr[28:32], uint32(len(pa.Values)))

	if _, err := w.Write(hdr[:]); err != nil {
		return err
	}

	writePadded := func(b []byte) error {
		if len(b) > 0 {
			if _, err := w.Write(b); err != nil {
				return err
			}
		}
		pad := align64(len(b)) - len(b)
		if pad > 0 {
			var zeros [64]byte
			_, err := w.Write(zeros[:pad])
			return err
		}
		return nil
	}

	if err := writePadded(pa.Tags); err != nil {
		return err
	}
	if len(pa.Masks) > 0 {
		mb := unsafe.Slice((*byte)(unsafe.Pointer(&pa.Masks[0])), len(pa.Masks)*8)
		if err := writePadded(mb); err != nil {
			return err
		}
	}
	if len(pa.Offsets) > 0 {
		ob := unsafe.Slice((*byte)(unsafe.Pointer(&pa.Offsets[0])), len(pa.Offsets)*4)
		if err := writePadded(ob); err != nil {
			return err
		}
	}
	if len(pa.Values) > 0 {
		vb := unsafe.Slice((*byte)(unsafe.Pointer(&pa.Values[0])), len(pa.Values)*4)
		if err := writePadded(vb); err != nil {
			return err
		}
	}
	return nil
}

// BakedFile représente un fichier .sillage mappé en mémoire zéro-copie.
type BakedFile struct {
	Poly   PolyArray
	mapped []byte
	close  func() error
}

// Close libère le mapping mémoire associé.
func (bf *BakedFile) Close() error {
	if bf.close != nil {
		err := bf.close()
		bf.close = nil
		return err
	}
	return nil
}

// OpenBaked mappe un fichier .sillage en mémoire (zéro-copie sur chaque table alignée 64B).
func OpenBaked(path string) (*BakedFile, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	size := int(st.Size())
	if size < bakedHeaderSize {
		_ = f.Close()
		return nil, errors.New("sillage: fichier baked trop court")
	}
	mapped, unmap, err := mmapReadOnly(f, size)
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	_ = f.Close()

	if string(mapped[0:4]) != string(bakedMagic[:]) {
		_ = unmap()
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
		close:  unmap,
	}, nil
}
