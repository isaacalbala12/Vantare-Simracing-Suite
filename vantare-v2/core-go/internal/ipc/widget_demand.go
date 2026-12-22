package ipc

type SettingsDemand interface{ Demand() Demand }

func Signals(intervalMS uint16, signals []Signal) Demand {
	var d Demand
	for _, s := range signals {
		d.Request(s, intervalMS)
	}
	return d
}

func Information(d *Demand, id string, slots bool) {
	var signal Signal
	switch id {
	case "trackTemperature", "airTemperature", "ambient", "wind", "rain", "wetness":
		signal = Weather
	case "track":
		signal = TrackName
		if slots {
			signal = Weather
		}
	case "estimatedLaps":
		signal = LapsRemaining
	case "totalLaps":
		signal = SessionInfo
	case "remaining", "time":
		signal = SessionClock
	case "lap":
		signal = LapCount
	case "position":
		signal = Positions
	case "lastLap", "bestLap":
		signal = LapTimes
	default:
		return
	}
	d.Request(signal, 250)
}
