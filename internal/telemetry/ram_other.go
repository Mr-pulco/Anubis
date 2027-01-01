//go:build !windows

package telemetry

func probeSystemRAMMB() (usedMB, totalMB float64) {
	return 0, 0
}
