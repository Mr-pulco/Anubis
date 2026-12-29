//go:build !windows

package reclaimer

func (r *Reclaimer) SaveStateFile(path string) error { return nil }
func RunWatchdog(parentPID uint32, stateFile string) error {
	return nil
}
