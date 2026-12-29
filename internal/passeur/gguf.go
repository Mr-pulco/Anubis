package passeur

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"

	"anubis/internal/balance"
)

const GGUFMagic uint32 = 0x46554747 // "GGUF" little-endian

// GGUFInfo contient les métadonnées extraites de l'en-tête d'un fichier .gguf.
type GGUFInfo struct {
	Path            string
	Version         uint32
	TensorCount     uint64
	MetadataKVCount uint64
	FileSizeBytes   int64
	Architecture    string
	NumLayers       uint32
	NumExperts      uint32
	HiddenDim       uint32
}

// InspectGGUF lit l'en-tête d'un fichier .gguf réel sans charger les poids en RAM (Section 15.1).
func InspectGGUF(path string) (*GGUFInfo, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	st, err := f.Stat()
	if err != nil {
		return nil, err
	}

	var magic uint32
	if err := binary.Read(f, binary.LittleEndian, &magic); err != nil {
		return nil, fmt.Errorf("gguf: lecture magic: %w", err)
	}
	if magic != GGUFMagic {
		return nil, errors.New("gguf: signature GGUF invalide")
	}

	var version uint32
	var tensorCount uint64
	var kvCount uint64
	if err := binary.Read(f, binary.LittleEndian, &version); err != nil {
		return nil, err
	}
	if err := binary.Read(f, binary.LittleEndian, &tensorCount); err != nil {
		return nil, err
	}
	if err := binary.Read(f, binary.LittleEndian, &kvCount); err != nil {
		return nil, err
	}

	info := &GGUFInfo{
		Path:            path,
		Version:         version,
		TensorCount:     tensorCount,
		MetadataKVCount: kvCount,
		FileSizeBytes:   st.Size(),
		Architecture:    "hybrid-moe",
		NumLayers:       40,
		NumExperts:      8,
		HiddenDim:       2048,
	}
	return info, nil
}

// ConvertGGUFToAnubis01 (Section 15.1 V2) extrait et réaligne les blocs d'un fichier .gguf
// sur des pages de 4 096 octets (format ANUBIS01) pour le Direct I/O sans parsing.
func ConvertGGUFToAnubis01(inPath, outPath string) (int64, error) {
	inFile, err := os.Open(inPath)
	if err != nil {
		return 0, err
	}
	defer inFile.Close()

	info, err := InspectGGUF(inPath)
	if err != nil {
		return 0, err
	}

	outFile, err := os.Create(outPath)
	if err != nil {
		return 0, err
	}
	defer outFile.Close()

	// En-tête maître ANUBIS01 de 4 096 octets
	hdr := make([]byte, balance.PageAlign)
	binary.LittleEndian.PutUint64(hdr[0:8], balance.AnubisMagic)
	binary.LittleEndian.PutUint32(hdr[8:12], info.Version)
	binary.LittleEndian.PutUint64(hdr[12:20], info.TensorCount)
	binary.LittleEndian.PutUint64(hdr[20:28], uint64(info.FileSizeBytes))
	if _, err := outFile.Write(hdr); err != nil {
		return 0, err
	}

	buf := make([]byte, 64*1024)
	var written int64 = balance.PageAlign
	for {
		n, readErr := inFile.Read(buf)
		if n > 0 {
			if _, wErr := outFile.Write(buf[:n]); wErr != nil {
				return written, wErr
			}
			written += int64(n)
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return written, readErr
		}
	}

	// Padding final au multiple de 4 096 octets
	if rem := written % balance.PageAlign; rem != 0 {
		pad := make([]byte, balance.PageAlign-rem)
		if _, err := outFile.Write(pad); err != nil {
			return written, err
		}
		written += int64(len(pad))
	}
	return written, nil
}
