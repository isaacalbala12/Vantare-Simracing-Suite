package lmu

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"vantare/core/internal/domain"
)

func garageBody(aero, suspension string) []byte {
	return []byte(`{"wearables":{"body":{"aero":` + aero + `},"suspension":` + suspension + `},"otro":1}`)
}

// Lo que LMU da por perdido pasa a integridad; lo que falta o no vale es hueco,
// nunca intacto.
func TestDecodeDamage(t *testing.T) {
	d, err := decodeDamage(garageBody("0.25", "[0,0.5,1,0.25]"))
	if err != nil || d.aero != when(0.75, true) || d.suspension != when([4]float64{1, 0.5, 0, 0.75}, true) {
		t.Fatalf("%+v %v", d, err)
	}
	if d, _ := decodeDamage(garageBody("0", "[0,0,0,0]")); d.aero != when(1.0, true) || !d.suspension.ok {
		t.Errorf("cero es intacto: %+v", d)
	}
	for _, aero := range []string{"null", "-0.1", "1.5", `"0"`, "1e999"} {
		if d, _ := decodeDamage(garageBody(aero, "[0,0,0,0]")); d.aero.ok {
			t.Errorf("aero %s: %+v", aero, d)
		}
	}
	for _, wheels := range []string{"null", "[]", "[0,0,0]", "[0,0,0,0,0]", "[0,null,0,0]", "[0,0,-1,0]", "[0,0,0,2]", "0", "{}"} {
		if d, _ := decodeDamage(garageBody("0", wheels)); d.suspension.ok {
			t.Errorf("suspensión %s: %+v", wheels, d)
		}
	}
	huge := append(garageBody("0", "[0,0,0,0]"), strings.Repeat(" ", maxResponseBytes)...)
	for _, body := range [][]byte{nil, []byte("null"), []byte("{}"), []byte("[]"), []byte("<html>"), []byte(`{"wearables":null}`), huge} {
		if d, _ := decodeDamage(body); d.ok() {
			t.Errorf("%.40s: %+v", body, d)
		}
	}
}

func TestDecodeRepair(t *testing.T) {
	for body, want := range map[string]optional[float64]{
		`{"damage":0,"total":30}`: when(0.0, true), `{"damage":92.5}`: when(92.5, true), `{"damage":3600}`: when(3600.0, true),
		`{"damage":-1}`: {}, `{"damage":3600.1}`: {}, `{"damage":1e999}`: {}, `{"damage":null}`: {}, `{"damage":"5"}`: {},
		`{"total":30}`: {}, `null`: {}, `{}`: {}, `[5]`: {}, `no`: {}, ``: {},
	} {
		if got := decodeRepair([]byte(body)); got != want {
			t.Errorf("%s: %+v, esperado %+v", body, got, want)
		}
	}
}

// damaged es la observación del jugador con esa respuesta de daños en la caché.
func damaged(t *testing.T, tr *translator, b []byte, build string, now, at time.Duration) domain.Damage {
	t.Helper()
	tr.rest.damage = garageDamage{aero: when(0.75, true), suspension: when([4]float64{1, 0.5, 0.875, 1}, true), repairS: when(42.0, true)}
	tr.rest.damageAt = at
	// Tras un hueco hacen falta dos imágenes que avancen para darla por fresca.
	tick(t, b, now-ms(20))
	see(t, tr, b, build, now-ms(20))
	tick(t, b, now)
	return see(t, tr, b, build, now).State.Player.Damage
}

// tick pone los relojes del juego en now: con ellos quietos todo sería viejo.
func tick(t *testing.T, b []byte, now time.Duration) {
	t.Helper()
	put64(b, 1700, 100+now.Seconds())
	put64(playerTele(t, b), 12, 100+now.Seconds())
}

func noGarage(t *testing.T, what string, d domain.Damage) {
	t.Helper()
	unavailable(t, what+": aero", d.Aero)
	unavailable(t, what+": suspensión", d.Suspension)
	unavailable(t, what+": ruedas", d.SuspensionWheels)
	unavailable(t, what+": reparación", d.RepairS)
}

// Aerodinámica, suspensión (la peor rueda) y reparación solo salen si la
// consulta es reciente y de esta sesión y este coche.
func TestDamageOnlyWhileRecentAndForThisCarAndSession(t *testing.T) {
	raw, build := frame47(t)
	raw = slices.Clone(raw)
	var tr translator
	tick(t, raw, ms(1000))
	see(t, &tr, raw, build, ms(1000))
	d := damaged(t, &tr, raw, build, ms(3000), ms(1100))
	near(t, "aero", d.Aero, 0.75)
	near(t, "suspensión", d.Suspension, 0.5)
	near(t, "reparación", d.RepairS, 42)
	same(t, "ruedas", d.SuspensionWheels.Value, [4]float64{1, 0.5, 0.875, 1})

	if tr.needsRefresh(ms(1100) + restTTL) {
		t.Error("refresco antes de tiempo")
	}
	if !tr.needsRefresh(ms(1101) + restTTL) {
		t.Error("no refresca al caducar")
	}
	noGarage(t, "vieja", damaged(t, &tr, raw, build, ms(4000), ms(1100)))

	// Otro coche: lo pedido antes es del anterior.
	row := playerRow(t, raw)
	putText(raw[row+vehicleFileOffset:][:vehicleFileSize], "OTRO_2.VEH")
	noGarage(t, "otro coche", damaged(t, &tr, raw, build, ms(5000), ms(4900)))
	near(t, "coche nuevo", damaged(t, &tr, raw, build, ms(5200), ms(5100)).Aero, 0.75)

	// Otra sesión, mismo coche.
	put32(raw, 1696, i32(raw, 1696)+1)
	noGarage(t, "otra sesión", damaged(t, &tr, raw, build, ms(6000), ms(5900)))
	near(t, "sesión nueva", damaged(t, &tr, raw, build, ms(6200), ms(6100)).Aero, 0.75)

	// Sin jugador no hay a quién ponérselo, y al volver empieza de nuevo.
	raw[row+196] = 0
	put64(raw, 1700, 106.3)
	see(t, &tr, raw, build, ms(6300))
	raw[row+196] = 1
	noGarage(t, "vuelve a subir", damaged(t, &tr, raw, build, ms(6400), ms(6250)))
}

func playerRow(t *testing.T, b []byte) int {
	t.Helper()
	for i := range int(i32(b, 1736)) {
		if row := scoringBase + i*scoringStride; b[row+196] == 1 {
			return row
		}
	}
	t.Fatal("sin jugador")
	return 0
}

func playerTele(t *testing.T, b []byte) []byte {
	t.Helper()
	slot := i32(b, playerRow(t, b))
	for i := range int(i32(b, 1736)) {
		if at := telemetryBase + i*telemetryStride; i32(b, at) == slot {
			return b[at:][:telemetryStride]
		}
	}
	t.Fatal("sin telemetría")
	return nil
}

func putText(dst []byte, s string) { clear(dst); copy(dst, s) }

// Las zonas van tal cual, el alerón suelto cuenta como la zona de detrás en lo
// peor y la carrocería es la media de lo que se dibuja.
func TestDamageZonesAndDetachedParts(t *testing.T) {
	raw, build := frame47(t)
	raw = slices.Clone(raw)
	tick(t, raw, ms(1))
	tele := playerTele(t, raw)
	copy(tele[dentsOffset:], []byte{1, 0, 0, 0, 1, 0, 0, 2})
	tele[detachedOffset] = 1
	for i := range 4 {
		tele[wheelDetachedOffset+i*wheelStride] = byte(i / 2)
	}
	d := once2(t, raw, build)
	same(t, "zonas", d.Zones.Value, [8]uint8{1, 0, 0, 0, 2, 0, 0, 2})
	same(t, "pieza suelta", d.PartDetached.Value, true)
	same(t, "ruedas sueltas", d.WheelsDetached.Value, [4]bool{false, false, true, true})
	same(t, "carrocería", d.Body, domain.Estimated(1-5.0/16))

	tele[dentsOffset], tele[wheelDetachedOffset] = 3, 2
	d = once2(t, raw, build)
	unavailable(t, "zona imposible", d.Zones)
	unavailable(t, "carrocería", d.Body)
	unavailable(t, "rueda imposible", d.WheelsDetached)
}

func once2(t *testing.T, raw []byte, build string) domain.Damage {
	t.Helper()
	return see(t, &translator{}, raw, build, ms(1)).State.Player.Damage
}

func TestVehicleFile(t *testing.T) {
	for in, want := range map[string]string{
		"51_26_FERR16908376.VEH": "51_26_FERR16908376", "mi coche-2.veh": "mi coche-2",
		"": "", ".VEH": "", "COCHE": "", "COCHE.DLL": "", `..\x.VEH`: "", "../x.VEH": "", `C:\x.VEH`: "",
		"a.b.VEH": "", " x.VEH": "", "x .VEH": "", "coche\xc3\xb1.VEH": "", "x\n.VEH": "",
		strings.Repeat("a", vehicleFileSize): "",
	} {
		raw := make([]byte, vehicleFileSize)
		copy(raw, in)
		if got := readVehicleFile(raw, ""); got != want {
			t.Errorf("%q: %q, esperado %q", in, got, want)
		}
	}
	raw, build := frame47(t)
	raw = slices.Clone(raw)
	putText(raw[playerRow(t, raw)+vehicleFileOffset:][:vehicleFileSize], "51_26_FERR16908376.VEH")
	same(t, "en la foto", once2(t, raw, build).VehicleFile, domain.Reliable("51_26_FERR16908376"))
}

// lmuServer hace de servicio local y cuenta lo que se le pide de daños.
type lmuServer struct {
	mu     sync.Mutex
	broken bool
	damage []time.Time
	repair int
}

func (s *lmuServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch r.URL.Path {
	case damagePath:
		s.damage = append(s.damage, time.Now())
		if s.broken {
			w.WriteHeader(http.StatusNotFound)
		}
		_, _ = w.Write(garageBody("0.25", "[0,0.5,0,0]"))
	case repairPath:
		s.repair++
		if s.broken {
			w.WriteHeader(http.StatusNotFound)
		}
		_, _ = w.Write([]byte(`{"damage":42,"total":70}`))
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

type fixedSource []byte

func (f fixedSource) read(destination, _ []byte) error { copy(destination, f); return nil }
func (fixedSource) Close() error                       { return nil }

// De punta a punta: sin nadie que los pida no se consultan; pedidos, como mucho
// una vez por segundo y llegan a la foto; si fallan, hueco.
func TestDamageIsPolledOnlyWhenWanted(t *testing.T) {
	raw, build := frame47(t)
	handler := &lmuServer{}
	server := httptest.NewServer(handler)
	defer server.Close()
	l := newLive(func() (frameSource, string, error) { return fixedSource(raw), build, nil })
	client := newRESTClient(0)
	client.base = server.URL
	l.poller = startPoller(context.Background(), client, 50*time.Millisecond)
	defer l.Close()

	start := time.Now()
	var last domain.Damage
	run := func(d time.Duration) {
		for until := time.Now().Add(d); time.Now().Before(until); time.Sleep(10 * time.Millisecond) {
			o, fresh, err := l.Poll(time.Since(start))
			if err != nil {
				t.Fatal(err)
			}
			if fresh && o.State.Player != nil {
				last = o.State.Player.Damage
			}
		}
	}
	run(300 * time.Millisecond)
	noGarage(t, "sin pedir", last)
	handler.mu.Lock()
	if len(handler.damage) != 0 || handler.repair != 0 {
		t.Fatalf("sin pedir: %d y %d consultas", len(handler.damage), handler.repair)
	}
	handler.mu.Unlock()

	l.WantDamage(true)
	run(2300 * time.Millisecond)
	if last.Aero.Value != 0.75 || last.Suspension.Value != 0.5 || last.RepairS.Value != 42 {
		t.Fatalf("pedidos: %+v", last)
	}
	handler.mu.Lock()
	for i := 1; i < len(handler.damage); i++ {
		if gap := handler.damage[i].Sub(handler.damage[i-1]); gap < damageInterval-20*time.Millisecond {
			t.Errorf("dos consultas a %v", gap)
		}
	}
	if n := len(handler.damage); n < 2 || n > 3 || handler.repair < 2 || handler.repair > 3 {
		t.Errorf("en 2,3 s: %d y %d consultas", n, handler.repair)
	}
	handler.broken = true
	handler.mu.Unlock()

	run(1200 * time.Millisecond)
	noGarage(t, "404", last)
}
