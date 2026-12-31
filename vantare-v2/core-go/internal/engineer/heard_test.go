package engineer

import (
	"bytes"
	"slices"
	"testing"
	"time"

	"vantare/core/internal/domain"
	"vantare/core/internal/flows"
)

// Si llega otra foto antes de entregar el hecho de boxes, se dice igual.
func TestPitFactFromAnEarlierPhotoIsStillSaid(t *testing.T) {
	s := photo()
	s.State.Cars[0].InPits = domain.Reliable(true)
	event := flows.PitEvent{Cursor: flows.Cursor{Epoch: 1, Index: 1}, Sequence: 9, Car: 7, InPits: true}
	var f families
	if got := evaluate(&f, s, Applied{Event: &event}, 0); !slices.Equal(got, []Intent{PitEntry}) {
		t.Fatal(got)
	}
}

func TestAGapDoesNotRearmTheSpotter(t *testing.T) {
	r, voice := voiced(t, LocaleEs)
	s, out := moving(), &bytes.Buffer{}
	at := time.Duration(0)
	step := func(y float64, d time.Duration) {
		s.Sequence++
		at += d
		s.State.Cars[1].Pose = domain.Reliable(domain.Pose{YM: y})
		ingest(t, r, s, Applied{}, at, out)
	}
	const away, left, right = 100.0, 3.0, -3.0
	step(left, 0)
	for range 40 { // dos segundos con el hueco de 50 ms cada 100 ms
		step(away, 50*ms)
		step(left, 50*ms)
	}
	if !slices.Equal(voice.intents, []Intent{CarLeft}) {
		t.Fatal(voice.intents)
	}
	step(right, 50*ms) // cambia de lado: al momento
	if !slices.Equal(voice.intents, []Intent{CarLeft, CarRight}) {
		t.Fatal("cambio de lado", voice.intents)
	}
	for range 12 { // se va de verdad y vuelve
		step(away, 50*ms)
	}
	for range 100 { // «derecha» aún sonaba: el nuevo sale detrás
		step(right, 50*ms)
	}
	// El izquierdo se ha ido de verdad: «libre» por ese lado, y «sigue ahí».
	if !slices.Equal(noStill(voice.intents), []Intent{CarLeft, CarRight, ClearLeft, CarRight}) {
		t.Fatal("tras medio segundo vuelve a avisar", voice.intents)
	}
}

func TestNoFuelTalkInThePitsNorWhileFilling(t *testing.T) {
	r, voice := voiced(t, LocaleEs)
	s, out := photo(), &bytes.Buffer{}
	at := time.Duration(0)
	step := func(litres float64, pits bool) {
		s.Sequence++
		at += 100 * ms
		s.State.Cars[0].InPits = domain.Reliable(pits)
		s.State.Player.Fuel = domain.Fuel{LevelL: domain.Reliable(litres), CapacityL: domain.Reliable(90.0)}
		ingest(t, r, s, Applied{}, at, out)
	}
	step(0.5, true)
	for litres := 0.5; litres < 1.9; litres += 0.02 { // repostando, a gotas
		step(litres, true)
	}
	step(1.9, false) // fuera, con el nivel recién subido
	if len(voice.intents) != 0 {
		t.Fatal(voice.intents)
	}
	step(1.8, false) // ya gasta
	if !slices.Equal(voice.intents, []Intent{FuelTwo}) {
		t.Fatal("si sigue siendo verdad, se dice", voice.intents)
	}
}
