//go:build !windows

package companion

type ContextSnapshot struct {
	App            string
	Title          string
	BackgroundApps []string
	IdleSeconds    int
	BatteryPct     int
	OnBattery      bool
}

func ObserveForeground() (app string, title string) {
	return "", ""
}

func ObserveContext() ContextSnapshot {
	return ContextSnapshot{BatteryPct: -1}
}
