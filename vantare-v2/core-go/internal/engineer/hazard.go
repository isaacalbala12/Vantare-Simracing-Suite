package engineer

import (
	"math"
	"time"

	"vantare/core/internal/crt"
	"vantare/core/internal/domain"
)

// Coche lento o parado delante. «Tu trazado» es por donde y a lo que pasó el
// propio piloto en vueltas anteriores, cada binM metros: sin esa referencia, se
// calla.
const (
	binM     = 10.0
	maxTrack = 30_000.0 // m
	// Un coche fuera de onLineM de tu trazada está en la escapatoria o en la
	// hierba: no es «delante».
	onLineM = 8
	// Lento es ir a menos de slowShare de lo que tú llevas ahí (así una horquilla
	// no lo parece: otra clase va al 85 % o más); parado, a menos de stoppedMps.
	slowShare  = 0.5
	stoppedMps = 3
	slowHold   = time.Second // un trompo que sigue no se dice
	// Yendo tú a menos de rollShare de lo tuyo, o a menos de fastMps, es una
	// neutralización, una avería o una curva de paso: nada.
	rollShare = 0.6
	fastMps   = 20
	// Margen para reaccionar: entre soonS y lateS para llegar, y no más lejos de
	// farM ni más cerca de nearM.
	soonS = 2
	lateS = 8
	farM  = 500
	nearM = 40
	// Como mucho un aviso cada hazardGap, salvo uno parado tras uno lento; de
	// cada coche, uno. Quien sale de
	// boxes no cuenta hasta que coge ritmo o pasa pitGrace.
	hazardGap = 20 * time.Second
	pitGrace  = 15 * time.Second
)

type linePoint struct {
	x, y, speed float32 // speed 0: sin datos
}

type road struct {
	track  trackKey
	points []linePoint
	// in es el punto por el que se está pasando y had lo que valía al entrar.
	in  *linePoint
	had float32
	// since es desde cuándo va lento cada coche; told, de cuál ya se avisó y no
	// se repite hasta que vuelva a andar.
	since map[domain.CarID]time.Duration
	told  map[domain.CarID]bool
	// pits es cuándo se le vio en boxes a quien aún no ha cogido ritmo.
	pits    map[domain.CarID]time.Duration
	session sessionKey
	saidAt  time.Duration
	said    bool
	wasSlow bool // lo último dicho fue uno lento
}

// forget olvida desde cuándo va lento cada coche; el trazado aprendido y lo ya
// avisado siguen.
func (r *road) forget() { clear(r.since); clear(r.pits) }

// usable dice si en esta foto puede haber un coche lento del que avisar: ni
// salida, ni formación, ni boxes, ni neutralización.
func usable(snapshot *domain.Snapshot) (*domain.Car, float64, float64, bool) {
	session, player, car := &snapshot.State.Session, snapshot.State.Player, snapshot.State.PlayerCar()
	if snapshot.State.SourceState != domain.SourceStateLive || player == nil || car == nil ||
		car.InPits != domain.Reliable(false) || session.GamePhase == domain.PhaseFullCourseYellow {
		return nil, 0, 0, false
	}
	if phase, ok := session.Timing.StartPhase.Current(); ok && phase != domain.StartPhaseRacing {
		return nil, 0, 0, false
	}
	if state, ok := session.State.Current(); ok && state != domain.SessionStateRunning {
		return nil, 0, 0, false
	}
	speed, moving := player.Telemetry.SpeedMps.Current()
	length, known := session.TrackLengthM.Current()
	if !moving || !known || !finite(speed, length) || length <= 0 || length > maxTrack {
		return nil, 0, 0, false
	}
	return car, speed, length, true
}

// bin es el punto aprendido a esa distancia de vuelta, o nil.
func (r *road) bin(d float64) *linePoint {
	n := len(r.points)
	if n == 0 || !finite(d) || d < 0 {
		return nil
	}
	return &r.points[int(d/binM)%n]
}

// off son los metros de un punto al trazado aprendido cerca de la distancia d.
func (r *road) off(d, x, y float64) float64 {
	n, at := len(r.points), int(d/binM)
	best := math.Inf(1)
	for i := at - 1; i <= at; i++ {
		a, b := r.points[(i+n)%n], r.points[(i+1+n)%n]
		if a.speed == 0 || b.speed == 0 {
			continue
		}
		ax, ay := float64(a.x), float64(a.y)
		vx, vy := float64(b.x)-ax, float64(b.y)-ay
		t := 0.0
		if l := float64(vx*vx) + float64(vy*vy); l > 0 {
			t = max(0, min(1, (float64((x-ax)*vx)+float64((y-ay)*vy))/l))
		}
		best = min(best, crt.Hypot(x-ax-float64(t*vx), y-ay-float64(t*vy)))
	}
	return best
}

// crawling dice si un rival va lento o parado en tu trazado, y a qué velocidad.
// moved dice que va a buen ritmo.
func (r *road) crawling(rival *domain.Car) (distance, speed float64, slow, moved bool) {
	d, placed := rival.LapDistanceM.Current()
	velocity, known := rival.VelocityMps.Current()
	pose, posed := reliable(rival.Pose)
	if rival.InPits != domain.Reliable(false) {
		return 0, 0, false, false
	}
	if !placed || !known || !posed || !finite(velocity[0], velocity[1], pose.XM, pose.YM) {
		return 0, 0, false, false
	}
	speed = crt.Hypot(velocity[0], velocity[1])
	ref := r.bin(d)
	if ref == nil || ref.speed < fastMps/2 {
		return d, speed, false, false
	}
	if speed >= slowShare*float64(ref.speed) {
		return d, speed, false, true
	}
	return d, speed, r.off(d, pose.XM, pose.YM) <= onLineM, false
}

// atPace dice si un rival en pista va ya a lo suyo.
func (r *road) atPace(rival *domain.Car) bool {
	_, _, _, moved := r.crawling(rival)
	return moved
}

// observe aprende el trazado propio y lleva desde cuándo va lento cada coche.
func (r *road) observe(snapshot *domain.Snapshot, now time.Duration) {
	car, speed, length, ok := usable(snapshot)
	if !ok {
		clear(r.since)
		return
	}
	name, _ := snapshot.State.Session.TrackName.Current()
	if key := (trackKey{name: name, length: length}); key != r.track {
		r.track, r.points, r.in = key, make([]linePoint, int(length/binM)+1), nil
		r.forget()
	}
	if session := (sessionKey{snapshot.Epoch, snapshot.State.Session.ID}); r.since == nil || session != r.session {
		r.session, r.said = session, false
		r.since, r.told, r.pits = map[domain.CarID]time.Duration{}, map[domain.CarID]bool{}, map[domain.CarID]time.Duration{}
	}
	for i := range snapshot.State.Cars {
		rival := &snapshot.State.Cars[i]
		if rival.ID == car.ID {
			continue
		}
		_, _, slow, _ := r.crawling(rival)
		if rival.InPits == domain.Reliable(true) {
			r.pits[rival.ID] = now
		} else if left, out := r.pits[rival.ID]; out && (now-left >= pitGrace || r.atPace(rival)) {
			delete(r.pits, rival.ID)
		}
		if _, out := r.pits[rival.ID]; out {
			slow = false
		}
		if _, was := r.since[rival.ID]; !slow {
			delete(r.since, rival.ID)
		} else if !was {
			r.since[rival.ID] = now
		}
	}
	// Lo propio se apunta después de mirar: nadie se compara consigo mismo.
	d, placed := car.LapDistanceM.Current()
	pose, posed := reliable(car.Pose)
	if placed && posed && finite(pose.XM, pose.YM) && speed >= fastMps/2 && d <= length {
		// Rodando muy por debajo de lo tuyo no se aprende nada.
		if p := r.bin(d); p != nil {
			if p != r.in {
				r.in, r.had = p, p.speed
			}
			if speed >= rollShare*float64(r.had) {
				// Una vuelta lenta suelta baja la referencia poco a poco: como
				// mucho un 10 % por pasada.
				*p = linePoint{float32(pose.XM), float32(pose.YM), max(float32(speed), r.had*0.9)}
			}
		}
	}
}

// gap son los metros que faltan por la pista hasta d.
func gap(mine, d, length float64) float64 {
	if g := d - mine; g >= 0 {
		return g
	}
	return d - mine + length
}

// ahead es el coche lento o parado más cercano del que toca avisar.
func (r *road) ahead(snapshot *domain.Snapshot, now time.Duration) (domain.CarID, Intent) {
	car, speed, length, ok := usable(snapshot)
	// Tras uno lento, el parado no espera.
	recent := r.said && now-r.saidAt < hazardGap
	if !ok || speed < fastMps || recent && !r.wasSlow {
		return 0, IntentNone
	}
	laps, known := car.Laps.Current()
	mine, placed := car.LapDistanceM.Current()
	if !known || laps == 0 || !placed {
		return 0, IntentNone
	}
	if ref := r.bin(mine); ref == nil || speed < rollShare*float64(ref.speed) {
		return 0, IntentNone
	}
	var id domain.CarID
	intent, nearest := IntentNone, math.Inf(1)
	for i := range snapshot.State.Cars {
		rival := &snapshot.State.Cars[i]
		since, slow := r.since[rival.ID]
		if !slow || now-since < slowHold || r.told[rival.ID] {
			continue
		}
		d, theirs, is, _ := r.crawling(rival)
		if recent && theirs >= stoppedMps {
			continue
		}
		g := gap(mine, d, length)
		closing := speed - theirs
		if !is || g < nearM || g > farM || g >= nearest || closing <= 0 || g < soonS*closing || g > lateS*closing {
			continue
		}
		id, intent, nearest = rival.ID, SlowCar, g
		if theirs < stoppedMps {
			intent = StoppedCar
		}
	}
	if recent && intent != StoppedCar {
		return 0, IntentNone
	}
	return id, intent
}

// still dice si el coche avisado sigue lento y delante.
func (r *road) still(snapshot *domain.Snapshot, id domain.CarID) bool {
	car, _, length, ok := usable(snapshot)
	if !ok {
		return false
	}
	mine, placed := car.LapDistanceM.Current()
	for i := range snapshot.State.Cars {
		if rival := &snapshot.State.Cars[i]; rival.ID == id {
			d, _, slow, _ := r.crawling(rival)
			g := gap(mine, d, length)
			return placed && slow && g > nearM/2 && g <= farM
		}
	}
	return false
}

func (r *road) say(id domain.CarID, intent Intent, now time.Duration) {
	if r.told != nil {
		r.told[id], r.said, r.saidAt, r.wasSlow = true, true, now, intent == SlowCar
	}
}
