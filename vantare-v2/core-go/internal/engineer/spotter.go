package engineer

import (
	"math"

	"vantare/core/internal/crt"
	"vantare/core/internal/domain"
	"vantare/core/internal/ipc"
)

// motion es la evidencia espacial de un coche: pose fiable, vector actual y
// fuera de boxes de forma fiable.
func motion(car *domain.Car) (domain.Pose, float64, float64, bool) {
	velocity, moving := car.VelocityMps.Current()
	pose, placed := reliable(car.Pose)
	inPits, known := reliable(car.InPits)
	ok := placed && moving && known && !inPits && finite(pose.XM, pose.YM, pose.YawRad, velocity[0], velocity[1])
	return pose, velocity[0], velocity[1], ok
}

// El coche al lado entra a spotterOnMps y no se va hasta bajar de spotterOffMps:
// rodando alrededor de una sola cifra, cada foto lo encendía y apagaba.
const (
	spotterOnMps  = 10
	spotterOffMps = 8
)

// spotterAvailability usa la misma evidencia que la evaluación; listo no
// implica solape ni pista despejada.
func spotterAvailability(snapshot *domain.Snapshot) ipc.Spotter {
	return availability(snapshot, spotterOnMps)
}

// availability es spotterAvailability con la velocidad mínima que toque.
func availability(snapshot *domain.Snapshot, floor float64) ipc.Spotter {
	if snapshot.State.SourceState != domain.SourceStateLive {
		return ipc.SpotterWaitingSource
	}
	player, car := snapshot.State.Player, snapshot.State.PlayerCar()
	if player == nil || car == nil {
		return ipc.SpotterWaitingPlayer
	}
	if car.InPits == domain.Reliable(true) {
		return ipc.SpotterWaitingPitLane
	}
	_, vx, vy, ok := motion(car)
	speed, known := reliable(player.Telemetry.SpeedMps)
	if !ok || !known || !finite(speed) {
		return ipc.SpotterUnavailableSpatial
	}
	if speed < floor || crt.Hypot(vx, vy) < floor {
		return ipc.SpotterWaitingLowSpeed
	}
	return ipc.SpotterReady
}

// evaluateSpotter es la ocupación actual; existing conserva la histéresis de lo
// ya comunicado.
func evaluateSpotter(snapshot *domain.Snapshot, existing Intent) Intent {
	return occupancy(snapshot, existing, spotterOnMps)
}

func occupancy(snapshot *domain.Snapshot, existing Intent, floor float64) Intent {
	if availability(snapshot, floor) != ipc.SpotterReady {
		return IntentNone
	}
	car := snapshot.State.PlayerCar()
	pose, vx, vy, _ := motion(car)
	sin, cos := crt.Sin(pose.YawRad), crt.Cos(pose.YawRad)
	var left, right bool
	for i := range snapshot.State.Cars {
		rival := &snapshot.State.Cars[i]
		if rival.ID == car.ID {
			continue
		}
		position, rx, ry, ok := motion(rival)
		if !ok {
			continue
		}
		dx, dy := position.XM-pose.XM, position.YM-pose.YM
		ahead := float64(dx*cos) + float64(dy*sin)
		across := float64(dx*sin) - float64(dy*cos)
		occupied := existing == ThreeWide || existing == CarLeft && across < 0 || existing == CarRight && across >= 0
		// Al entrar en solape, menos de 12 m/s de diferencia por componente.
		if !occupied && (math.Abs(vx-rx) >= 12 || math.Abs(vy-ry) >= 12) {
			continue
		}
		switch classify(ahead, across, occupied) {
		case CarLeft:
			left = true
		case CarRight:
			right = true
		}
	}
	switch {
	case left && right:
		return ThreeWide
	case left:
		return CarLeft
	case right:
		return CarRight
	}
	return IntentNone
}

// classify coloca un rival en los ejes del coche (delante, derecha).
func classify(aheadM, rightM float64, overlapping bool) Intent {
	if !finite(aheadM, rightM) || math.Abs(rightM) <= 1.8 || math.Abs(rightM) > 20 {
		return IntentNone
	}
	length := 4.5
	if overlapping {
		length = 5
	} else if aheadM > 0 {
		length = 4.9
	}
	if math.Abs(aheadM) >= length {
		return IntentNone
	}
	if rightM < 0 {
		return CarLeft
	}
	return CarRight
}
