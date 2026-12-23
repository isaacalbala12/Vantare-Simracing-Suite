package core

import (
	"testing"

	"vantare/core/internal/domain"
)

type gapQ = domain.Quality[domain.Gap]

func derive(state *domain.State) { (&deriver{}).run(state, &progress{}) }

func classed(id, position uint32, class domain.ClassID) domain.Car {
	return domain.Car{ID: domain.CarID(id), Position: rel(position), Class: &domain.Class{ID: class}}
}

func timeGap(s float64) gapQ { return rel(domain.GapTime(s)) }
func estGap(s float64) gapQ  { return est(domain.GapTime(s)) }

func TestRelativeWrapsAtTheLine(t *testing.T) {
	for _, tc := range []struct {
		pl     uint32
		pd     float64
		rl     uint32
		rd     float64
		pt, rt float64
		laps   int32
		secs   float64
	}{
		{5, 900, 6, 100, 90, 10, 0, 20},
		{6, 100, 5, 900, 10, 90, 0, -20},
		{5, 100, 6, 200, 10, 20, 1, 10},
		{6, 200, 5, 100, 20, 10, -1, -10},
		{5, 100, 5, 100, 10, 10, 0, 0},
	} {
		s := domain.State{
			Player: &domain.Player{Car: 1},
			Cars: []domain.Car{
				{ID: 1, Laps: rel(tc.pl), LapDistanceM: rel(tc.pd), TrackTimeS: rel(tc.pt), BestLapS: rel(100.0)},
				{ID: 2, Laps: rel(tc.rl), LapDistanceM: rel(tc.rd), TrackTimeS: rel(tc.rt)},
			},
		}
		s.Session.TrackLengthM = rel(1000.0)
		rival, mine := &s.Cars[1], &s.Cars[0]
		derive(&s)
		eq(t, rival.RelativeLaps, est(tc.laps), "vueltas")
		eq(t, rival.RelativeS, est(tc.secs), "segundos")
		rival.RelativeS, rival.InPits = f64{}, rel(true)
		derive(&s)
		eq(t, rival.RelativeS, f64{}, "en boxes")
		rival.InPits = rel(false)
		mine.BestLapS, mine.LastLapS = f64{}, rel(100.0)
		derive(&s)
		eq(t, rival.RelativeS, est(tc.secs), "última vuelta")
		rival.RelativeS, s.Session.TrackLengthM = f64{}, f64{}
		derive(&s)
		eq(t, rival.RelativeLaps, domain.Quality[int32]{}, "sin longitud")
		eq(t, rival.RelativeS, f64{}, "sin estimada ni longitud")
		s.Session.TrackLengthM = rel(1000.0)
		rival.RelativeS, mine.LastLapS = f64{}, f64{}
		derive(&s)
		eq(t, rival.RelativeS, f64{}, "sin periodo")
		for _, player := range []*domain.Player{nil, {Car: 999}} {
			s.Player = player
			derive(&s)
			eq(t, rival.RelativeS, f64{}, "sin jugador")
			eq(t, rival.RelativeLaps, domain.Quality[int32]{}, "sin jugador")
		}
	}
}

func TestRelativePrefersTheAdapterAndACurrentPeriod(t *testing.T) {
	for _, native := range []f64{rel(2.5), est(-3.0)} {
		s := domain.State{Player: &domain.Player{Car: 1}, Cars: []domain.Car{
			{ID: 1, BestLapS: rel(100.0), TrackTimeS: rel(90.0)},
			{ID: 2, RelativeS: native, InPits: rel(true), TrackTimeS: rel(10.0)},
		}}
		derive(&s)
		eq(t, s.Cars[1].RelativeS, native, "nativo en boxes")
		s.Cars[1].InPits = rel(false)
		derive(&s)
		eq(t, s.Cars[1].RelativeS, native, "no sustituir por +20 s")
		s.Player = nil
		derive(&s)
		eq(t, s.Cars[1].RelativeS, f64{}, "sin jugador")
	}
	for _, tc := range []struct{ period, want f64 }{
		{est(100.0), est(20.0)}, {rel(100.0), est(20.0)}, {old(100.0), f64{}}, {f64{}, f64{}},
		{est(0.0), f64{}}, {est(-1.0), f64{}}, {est(nan), f64{}}, {est(inf), f64{}},
	} {
		s := domain.State{Player: &domain.Player{Car: 1}, Cars: []domain.Car{
			{ID: 1, EstimatedLapS: tc.period, TrackTimeS: rel(90.0)},
			{ID: 2, EstimatedLapS: tc.period, TrackTimeS: rel(10.0)},
		}}
		derive(&s)
		eq(t, s.Cars[1].RelativeS, tc.want, "periodo estimado")
		s.Cars[1].RelativeS, s.Cars[1].TrackTimeS = f64{}, old(10.0)
		derive(&s)
		eq(t, s.Cars[1].RelativeS, f64{}, "rival caducado")
	}
}

func TestClassPositions(t *testing.T) {
	cars := []domain.Car{classed(1, 1, 10), classed(2, 2, 20), classed(3, 3, 10), classed(4, 4, 20), classed(5, 5, 10)}
	cars[2].ClassPosition = rel(uint32(9))
	cars[4].ClassPosition = old(uint32(1))
	(&deriver{}).classPositions(cars, 0)
	for i, want := range []domain.Quality[uint32]{est(uint32(1)), est(uint32(1)), rel(uint32(9)), est(uint32(2)), est(uint32(3))} {
		eq(t, cars[i].ClassPosition, want, "rango")
	}
	cars = []domain.Car{classed(1, 1, 10), classed(2, 2, 10), classed(3, 3, 20)}
	cars[1].Position = domain.Quality[uint32]{}
	(&deriver{}).classPositions(cars, 0)
	eq(t, cars[0].ClassPosition, domain.Quality[uint32]{}, "clase incompleta")
	eq(t, cars[2].ClassPosition, est(uint32(1)), "otra clase")
}

func TestGaps(t *testing.T) {
	d := &deriver{}
	cars := []domain.Car{classed(1, 1, 0), classed(2, 2, 0), classed(3, 3, 0), classed(4, 4, 0)}
	cars[1].GapLeader, cars[2].GapAhead, cars[3].GapLeader = timeGap(2), timeGap(1.5), timeGap(9)
	d.gaps(cars)
	eq(t, cars[1].GapAhead, estGap(2), "intervalo de 2")
	eq(t, cars[2].GapLeader, estGap(3.5), "líder de 3")
	eq(t, cars[3].GapAhead, estGap(5.5), "intervalo de 4")
	eq(t, cars[0].GapAhead, gapQ{}, "el líder no tiene delante")

	lapped := rel(domain.GapLaps(1))
	cars = []domain.Car{classed(1, 1, 0), classed(2, 2, 0)}
	cars[1].GapLeader, cars[1].GapAhead = lapped, timeGap(1.5)
	d.gaps(cars)
	eq(t, cars[1].GapLeader, lapped, "en vueltas no se sustituye")

	s := domain.State{Cars: []domain.Car{classed(1, 1, 10), classed(2, 2, 10)}}
	s.Cars[1].GapAhead = timeGap(2.5)
	derive(&s)
	eq(t, s.Cars[0].GapLeader, timeGap(0), "cero del líder")
	eq(t, s.Cars[1].GapAhead, timeGap(2.5), "nativo")
	eq(t, s.Cars[1].GapClassLeader, estGap(2.5), "clase")

	for _, position := range []domain.Quality[uint32]{est(uint32(1)), old(uint32(1)), {}} {
		cars = []domain.Car{classed(1, 1, 10)}
		cars[0].Position = position
		d.gaps(cars)
		eq(t, cars[0].GapLeader, gapQ{}, "solo posición fiable")
	}
	for _, native := range []gapQ{timeGap(3), rel(domain.GapLaps(1)), est(domain.GapLaps(2))} {
		s = domain.State{Cars: []domain.Car{classed(1, 1, 10), classed(2, 2, 10)}}
		s.Cars[0].GapLeader, s.Cars[1].GapLeader, s.Cars[1].GapClassLeader = native, timeGap(4), native
		derive(&s)
		eq(t, s.Cars[0].GapLeader, native, "nativo del líder")
		eq(t, s.Cars[1].GapClassLeader, native, "nativo de clase")
		s.Cars[0].GapLeader = timeGap(0)
		derive(&s)
		eq(t, s.Cars[1].GapClassLeader, native, "nativo con base en segundos")
	}
	cars = []domain.Car{classed(1, 1, 10)}
	cars[0].GapLeader = old(domain.GapTime(9))
	d.gaps(cars)
	eq(t, cars[0].GapLeader, timeGap(0), "obsoleto del líder")

	cars = []domain.Car{classed(1, 1, 0), classed(2, 2, 0), classed(3, 4, 0), classed(4, 5, 0)}
	cars[1].GapLeader, cars[2].GapLeader, cars[3].GapLeader = rel(domain.GapLaps(1)), timeGap(8), timeGap(7)
	d.gaps(cars)
	eq(t, cars[1].GapAhead, gapQ{}, "vuelta de diferencia")
	eq(t, cars[2].GapAhead, gapQ{}, "falta la posición 3")
	eq(t, cars[3].GapAhead, gapQ{}, "resta negativa")
	cars = []domain.Car{classed(1, 1, 0), classed(2, 2, 0)}
	cars[1].GapLeader, cars[1].GapAhead = timeGap(3), old(domain.GapTime(99))
	d.gaps(cars)
	eq(t, cars[1].GapAhead, estGap(3), "obsoleto sustituido")
}

func TestClassGaps(t *testing.T) {
	d := &deriver{}
	cars := []domain.Car{classed(1, 1, 10), classed(2, 3, 10), classed(3, 5, 10)}
	d.classPositions(cars, 0)
	cars[0].GapLeader, cars[1].GapLeader, cars[2].GapLeader = timeGap(0), timeGap(2), timeGap(3.5)
	d.classGaps(&domain.State{Cars: cars}, &progress{})
	eq(t, cars[0].GapClassLeader, estGap(0), "líder")
	eq(t, cars[1].GapClassLeader, estGap(2), "2º")
	eq(t, cars[1].GapClassAhead, estGap(2), "2º")
	eq(t, cars[2].GapClassLeader, estGap(3.5), "3º")
	eq(t, cars[2].GapClassAhead, estGap(1.5), "3º")

	cars = []domain.Car{classed(1, 1, 10), classed(2, 2, 20), classed(3, 3, 10), classed(4, 4, 20)}
	d.classPositions(cars, 0)
	cars[2].GapClassAhead, cars[3].GapClassLeader = timeGap(1.5), timeGap(6)
	d.classGaps(&domain.State{Cars: cars}, &progress{})
	eq(t, cars[0].GapClassLeader, estGap(0), "líder")
	eq(t, cars[2].GapClassLeader, estGap(1.5), "encadenado")
	eq(t, cars[2].GapClassAhead, timeGap(1.5), "nativo")
	eq(t, cars[3].GapClassLeader, timeGap(6), "nativo")
	eq(t, cars[3].GapClassAhead, estGap(6), "desde el líder de clase")
	eq(t, cars[1].GapClassAhead, gapQ{}, "líder de clase")

	cars = []domain.Car{classed(1, 1, 10), classed(2, 2, 10), classed(3, 3, 10)}
	d.classPositions(cars, 0)
	cars[1].ClassPosition = domain.Quality[uint32]{}
	cars[0].GapLeader, cars[2].GapLeader = timeGap(0), timeGap(4)
	d.classGaps(&domain.State{Cars: cars}, &progress{})
	eq(t, cars[2].GapClassLeader, gapQ{}, "hueco de rango")

	cars = []domain.Car{classed(1, 1, 10), classed(2, 2, 10)}
	d.classPositions(cars, 0)
	cars[0].GapLeader, cars[1].GapLeader = timeGap(30), rel(domain.GapLaps(1))
	d.classGaps(&domain.State{Cars: cars}, &progress{})
	eq(t, cars[1].GapClassLeader, gapQ{}, "vuelta de por medio")
	eq(t, cars[1].GapClassAhead, gapQ{}, "vuelta de por medio")
}

func TestLapsRemaining(t *testing.T) {
	type q = domain.Quality[uint32]
	s := domain.State{Cars: []domain.Car{classed(1, 1, 10), classed(2, 2, 10)}}
	s.Cars[0].Laps, s.Cars[1].Laps = rel(uint32(10)), rel(uint32(9))
	derive(&s)
	eq(t, s.Session.LapsRemaining, q{}, "sin total")
	s.Session.LapsTotal = rel(uint32(50))
	s.Cars[0].Laps = old(uint32(10))
	derive(&s)
	eq(t, s.Session.LapsRemaining, q{}, "sin vueltas del líder")
	s.Cars[0].Laps = rel(uint32(10))
	derive(&s)
	eq(t, s.Session.LapsRemaining, est(uint32(40)), "derivado")
	s.Session.LapsRemaining = rel(uint32(39))
	derive(&s)
	eq(t, s.Session.LapsRemaining, rel(uint32(39)), "nativo")
	s.Session.LapsRemaining = old(uint32(12))
	derive(&s)
	eq(t, s.Session.LapsRemaining, est(uint32(40)), "obsoleto sustituido")
	s.Session.LapsRemaining, s.Cars[0].Laps = q{}, rel(uint32(60))
	derive(&s)
	eq(t, s.Session.LapsRemaining, est(uint32(0)), "acotado a cero")
}

// Tras un hueco en la general no se sabe a qué clase pertenece el que falta.
func TestClassPositionsStopAtADiscardedRow(t *testing.T) {
	cars := []domain.Car{classed(1, 1, 10), classed(2, 3, 10), classed(3, 4, 20)}
	(&deriver{}).classPositions(cars, 2)
	eq(t, cars[0].ClassPosition, est(uint32(1)), "delante del hueco")
	eq(t, cars[1].ClassPosition, domain.Quality[uint32]{}, "detrás del hueco")
	eq(t, cars[2].ClassPosition, domain.Quality[uint32]{}, "otra clase detrás del hueco")
}
