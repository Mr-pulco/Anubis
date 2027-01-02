//go:build !windows

package sillage

// OpenBakedDirect bascule sur OpenBaked sur les systèmes non-Windows.
func OpenBakedDirect(path string) (*BakedFile, error) {
	return OpenBaked(path)
}
