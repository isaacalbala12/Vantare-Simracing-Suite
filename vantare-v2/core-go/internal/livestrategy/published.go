package livestrategy

import "vantare/core/internal/domain"

// Published es el consejo como viaja en la foto. Sin veredicto o sin ventana no
// lleva los números que la necesitan. Mientras se confirma que llegas, un «no
// llegas» en espera se publica como Confirming y tampoco dice cuándo parar ni
// cuánto.
func (a *Advice) Published() domain.Strategy {
	s := domain.Strategy{Held: a.Held != "", Reason: published(a.Reason)}
	switch a.Shown() {
	case Finish:
		s.Verdict = domain.VerdictFinish
	case Stop:
		s.Verdict = domain.VerdictStop
	default:
		return s
	}
	switch a.Confidence {
	case Probable:
		s.Confidence = domain.ConfidenceProbable
	case Sure:
		s.Confidence = domain.ConfidenceSure
	}
	switch a.Alert {
	case AlertFinish:
		s.Alert = domain.StrategyAlertFinish
	case AlertShort:
		s.Alert = domain.StrategyAlertShort
	case AlertSoon:
		s.Alert = domain.StrategyAlertSoon
	case AlertNow:
		s.Alert = domain.StrategyAlertNow
	}
	s.AgeS, s.RaceLaps = a.Age.Seconds(), uint32(a.RaceLaps)
	if (a.MarginLaps >= 0) == (s.Verdict == domain.VerdictFinish) { // si no, contradice
		s.MarginLaps = a.MarginLaps
	}
	confirming := a.Reason == reasonConfirming || a.Reason == reasonFewFinish
	if confirming && s.Verdict == domain.VerdictStop {
		s.Alert = domain.StrategyAlertShort
		if s.Held {
			s.Reason = domain.StrategyConfirming
		}
	}
	if s.Verdict == domain.VerdictStop && !confirming && a.LastStopLap > 0 && a.MinimumStops > 0 {
		s.LastStopLap, s.Stops = uint32(a.LastStopLap), uint32(a.MinimumStops)
		s.FirstStopLap = uint32(min(a.FirstStopLap, a.LastStopLap))
		s.FuelAddL, s.EnergyAdd, s.SavingPerLap = a.Fuel.Add, a.Energy.Add, a.SavingPerLap
	}
	return s
}

func published(reason string) domain.StrategyReason {
	switch reason {
	case reasonFuel:
		return domain.StrategyFuel
	case reasonEnergy:
		return domain.StrategyEnergy
	case reasonNoWindow:
		return domain.StrategyNoWindow
	case reasonNoEnergy, reasonNoUse, reasonClass:
		return domain.StrategyFuelOnly
	case reasonFewLaps, reasonFewFinish:
		return domain.StrategyFewLaps
	case reasonNeutral:
		return domain.StrategyNeutral
	case reasonRain:
		return domain.StrategyRain
	case reasonConfirming:
		return domain.StrategyConfirming
	case reasonLeader:
		return domain.StrategyLeader
	case reasonPits:
		return domain.StrategyPits
	}
	return domain.StrategyOther
}
