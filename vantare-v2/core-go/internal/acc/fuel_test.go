package acc

import (
	"testing"
	"time"

	"vantare/core/internal/domain"
)

// ACC publica el depósito en litros: en la captura real physics.fuel / fuelXLap
// es fuelEstimatedLaps, y fuelXLap está documentado en litros (#3049).
func TestFuelTankInLitres(t *testing.T) {
	replay := openCorpus(t)
	for range 1000 {
		at, more := replay.NextRecordedAt()
		if !more {
			break
		}
		o, ok, err := replay.Poll(at)
		if err != nil {
			t.Fatal(err)
		}
		if !ok || o.State.Player == nil || o.State.Player.Fuel.LapsLeft.Level == domain.QualityUnavailable {
			continue
		}
		f := o.State.Player.Fuel
		if f.LevelL != domain.Reliable(62.0) || f.CapacityL != domain.Reliable(120.0) {
			continue // las páginas aún no han llegado todas
		}
		if got := f.LevelL.Value / f.PerLapL.Value; got-f.LapsLeft.Value > 1e-4 || f.LapsLeft.Value-got > 1e-4 {
			t.Fatalf("nivel/consumo = %v, ACC dice %v vueltas", got, f.LapsLeft.Value)
		}
		return
	}
	t.Fatal("la captura real nunca da 62 L de 120")
}

// Lo que falta, está a cero o congelado no es un depósito vacío.
func TestFuelTankStaysQuietWhenInDoubt(t *testing.T) {
	static := func(car string, maxFuel float32) []byte {
		b := make([]byte, 820)
		putWide(b, 0, "1.9")
		putWide(b, 30, "1.10")
		putWide(b, 68, car)
		putF(b, 416, maxFuel)
		return b
	}
	packet := int32(0)
	physics := func(fuel float32) []byte {
		packet++
		b := make([]byte, 800)
		putI(b, 0, packet)
		putI(b, 20, 6000)
		putF(b, 12, fuel)
		return b
	}
	graphics := func(status int32) []byte {
		packet++
		b := make([]byte, 1588)
		putI(b, 0, packet)
		putI(b, 4, status)
		return b
	}
	tr := newTranslator(0)
	at := time.Second
	feed := func(kind int, b []byte) {
		if _, err := tr.shm(kind, b, at); err != nil {
			t.Fatal(err)
		}
	}
	look := func(now time.Duration) (domain.SessionID, domain.Fuel) {
		o, ok := tr.observe(now)
		if !ok || o.State.Player == nil {
			t.Fatal("sin piloto")
		}
		return o.State.Session.ID, o.State.Player.Fuel
	}
	feed(pageStatic, static("bmw_m4_gt3", 120))
	feed(pageGraphics, graphics(2))
	feed(pagePhysics, physics(40))
	session, f := look(at)
	if f.LevelL != domain.Reliable(40.0) || f.CapacityL != domain.Reliable(120.0) {
		t.Fatalf("depósito %+v de %+v", f.LevelL, f.CapacityL)
	}

	for name, value := range map[string]float32{"cero": 0, "negativo": -1} {
		at += time.Millisecond
		feed(pagePhysics, physics(value))
		if _, f = look(at); f.LevelL.Level != domain.QualityUnavailable {
			t.Errorf("nivel %s publicado como %+v", name, f.LevelL)
		}
	}

	at += time.Millisecond
	feed(pagePhysics, physics(39))
	if _, f = look(at + shmTTL); f.LevelL.Level != domain.QualityStale || f.CapacityL.Level != domain.QualityStale {
		t.Errorf("congelado: %+v de %+v", f.LevelL, f.CapacityL)
	}
	feed(pageGraphics, graphics(3))
	if _, f = look(at); f.LevelL.Level != domain.QualityStale {
		t.Errorf("en pausa: %+v", f.LevelL)
	}
	feed(pagePhysics, make([]byte, 800))
	feed(pageGraphics, graphics(2))
	if _, f = look(at); f.LevelL.Level == domain.QualityReliable {
		t.Errorf("physics a cero: %+v", f.LevelL)
	}

	// Otro coche: otra sesión, y sin capacidad no se inventa una.
	at += time.Millisecond
	feed(pageStatic, static("porsche_992_gt3_r", 0))
	feed(pageGraphics, graphics(2))
	feed(pagePhysics, physics(30))
	next, f := look(at)
	if next == session {
		t.Error("el cambio de coche conserva la sesión y sus consumos")
	}
	if f.LevelL != domain.Reliable(30.0) || f.CapacityL.Level != domain.QualityUnavailable {
		t.Errorf("coche nuevo: %+v de %+v", f.LevelL, f.CapacityL)
	}
}
