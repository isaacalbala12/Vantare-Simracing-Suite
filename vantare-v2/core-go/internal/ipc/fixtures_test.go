package ipc

func DefaultEngineerSettings() EngineerSettings {
	return EngineerSettings{Version: 1, Enabled: true, Locale: "es", Families: EngineerFamilies{Fuel: true, Flags: true, Pitstops: true, Laps: true}}
}
