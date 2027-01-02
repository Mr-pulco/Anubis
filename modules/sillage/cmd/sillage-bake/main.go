package main

import (
	"encoding/binary"
	"flag"
	"fmt"
	"io"
	"os"
	"sillage"
)

// Outil CLI de fonderie hors-ligne : convertit un fichier brut de uint32 little-endian
// en archive .sillage alignée sur 64 octets prête pour mmap (OpenBaked).
func main() {
	inPath := flag.String("in", "", "Fichier binaire source (uint32 little-endian)")
	outPath := flag.String("out", "", "Fichier .sillage destination (aligné 64 octets)")
	flag.Parse()

	if *inPath == "" || *outPath == "" {
		fmt.Fprintln(os.Stderr, "Usage: sillage-bake -in data.bin -out data.sillage")
		os.Exit(2)
	}

	raw, err := os.ReadFile(*inPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Erreur lecture %s: %v\n", *inPath, err)
		os.Exit(1)
	}
	n := len(raw) / 4
	vals := make([]uint32, n)
	for i := 0; i < n; i++ {
		vals[i] = binary.LittleEndian.Uint32(raw[i*4 : (i+1)*4])
	}

	pa := sillage.EncodePoly(vals)
	out, err := os.Create(*outPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Erreur création %s: %v\n", *outPath, err)
		os.Exit(1)
	}
	if err := sillage.WriteBaked(out, pa); err != nil {
		_ = out.Close()
		fmt.Fprintf(os.Stderr, "Erreur écriture %s: %v\n", *outPath, err)
		os.Exit(1)
	}
	st, _ := out.Seek(0, io.SeekCurrent)
	_ = out.Close()

	fmt.Printf("Baked %d éléments (%d o brut -> %d o .sillage, ratio %.2fx)\n",
		n, len(raw), st, float64(len(raw))/float64(max(1, int(st))))
}
