//go:build !windows

package companion

func ObserveForeground() (app string, title string) {
	return "", ""
}
