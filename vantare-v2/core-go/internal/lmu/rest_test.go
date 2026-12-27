package lmu

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"vantare/core/internal/domain"
)

func TestStandingsKeepNumbersAndDropAmbiguousSlots(t *testing.T) {
	rows, err := decodeStandings([]byte(`[
		{"slotID":0,"player":true,"position":3,"carNumber":"007","vehicleName":" Team A "},
		{"slotID":4,"carNumber":"91","vehicleName":"Team B"},
		{"slotID":4,"carNumber":"50","vehicleName":"Team C"},
		{"slotID":5,"carNumber":"A3","vehicleName":"Team D"},
		{"slotID":-1,"carNumber":"8"},
		{"carNumber":"6","vehicleName":"No slot"}]`))
	if err != nil || len(rows) != 1 || rows[0] != (carNumber{number: "007", vehicle: "Team A"}) {
		t.Fatalf("filas %+v, %v", rows, err)
	}
	if rows, err := decodeStandings([]byte("[null]")); err != nil || len(rows) != 0 {
		t.Errorf("[null]: %+v, %v", rows, err)
	}
	for body, want := range map[string]error{"null": errEmpty, " ": errEmpty, "": errEmpty} {
		if _, err := decodeStandings([]byte(body)); err != want {
			t.Errorf("%q: %v", body, err)
		}
	}
}

func TestMalformedOrOversizedBodiesAreRejected(t *testing.T) {
	deep := strings.Repeat("[", 200) + strings.Repeat("]", 200)
	for _, body := range []string{
		`[{"slotID":1,"carNumber":"1"},{"vehicleName":7}]`,
		`[{"slotID":3.5}]`, `[{"slotID":-0}]`, `[{"slotID":"1"}]`, `[{"slotID":2147483648}]`,
		`[] {}`, `{"slotID":1}`,
		`[{"slotID":2,"carNumber":"7","ignored":1e400}]`,
		`[{"slotID":2,"carNumber":"7","ignored":{"nested":[1e400]}}]`,
		`[{"slotID":2,"carNumber":"7","ignored":{"nested":[1,]}}]`,
		`[{"slotID":2,"carNumber":"7"},false]`,
		`[{"slotID":2,"carNumber":"7","ignored":"\ud800"}]`,
		`[{"slotID":2,"carNumber":"7","ignored":` + deep + `}]`,
		"[{\"slotID\":2,\"carNumber\":\"7\",\"ignored\":\"\xff\"}]",
	} {
		if _, err := decodeStandings([]byte(body)); err != errMalformed {
			t.Errorf("%.60q: %v", body, err)
		}
	}
	huge := bytes.Repeat([]byte{' '}, maxResponseBytes+1)
	if _, err := decodeStandings(huge); err != errTooLarge {
		t.Errorf("standings grande: %v", err)
	}
	if _, err := decodeSession(huge); err != errTooLarge {
		t.Errorf("sesión grande: %v", err)
	}
	for _, body := range []string{`[]`, `{"trackName":3}`, `{"session":1}`, `{"x":1e400}`} {
		if _, err := decodeSession([]byte(body)); err != errMalformed {
			t.Errorf("sesión %s: %v", body, err)
		}
	}
}

func TestIgnoredDataDuplicatesAndAuxiliarySignals(t *testing.T) {
	for _, test := range []struct {
		body string
		slot int32
		want carNumber
	}{
		{`[{"slotID":1,"slotID":2,"carNumber":"7","carNumber":"007","vehicleName":"Car-2","ignored":{"nested":[null,true,2.5,"text",{"a":3}]}}]`,
			2, carNumber{number: "007", vehicle: "Car-2"}},
		{`[{"slotID":7,"carNumber":"A3","vehicleName":"Car-7","pitstops":2,"veFraction":0.5,"flag":"BLACK","finishStatus":"FSTAT_NONE"}]`,
			7, carNumber{vehicle: "Car-7", pitStops: when(uint32(2), true), energy: when(0.5, true), flag: when(domain.FlagKindBlack, true)}},
		{`[{"slotID":7,"carNumber":"7","vehicleName":"Car-7","pitstops":-1,"veFraction":1.1,"flag":3}]`,
			7, carNumber{number: "7", vehicle: "Car-7"}},
		{`[{"slotID":7,"carNumber":"12345","pitstops":10001}]`, 7, carNumber{}},
	} {
		rows, err := decodeStandings([]byte(test.body))
		if err != nil || rows[test.slot] != test.want {
			t.Errorf("%.60s: %+v, %v", test.body, rows[test.slot], err)
		}
	}
}

func TestSessionInfoMapsOnlyPositiveEvidence(t *testing.T) {
	info, err := decodeSession([]byte(`{"trackName":" Circuito ","session":"race1","yellowFlagState":3,"currentEventTime":-1}`))
	if err != nil || info.track != when("Circuito", true) || info.kind != race || !info.globalYellow {
		t.Fatalf("%+v, %v", info, err)
	}
	for code, want := range map[string]bool{
		"2": true, "3": true, "4": true, "5": true, "2.0": true, "5e0": true,
		"-1": false, "0": false, "1": false, "6": false, "7": false, "99": false, "2.5": false, "3.001": false, "4.999": false,
		`"3"`: false, `"invalid"`: false, "true": false, "[]": false, "{}": false, "null": false,
	} {
		info, err := decodeSession([]byte(`{"yellowFlagState":` + code + `}`))
		if err != nil || info.globalYellow != want {
			t.Errorf("código %s: %v, %v", code, info.globalYellow, err)
		}
	}
	flags, err := decodeSession([]byte(`{"sectorFlag":["YELLOW","invalid","GREEN"]}`))
	want := []domain.Flag{
		{Kind: domain.FlagKind{Tag: domain.FlagKindYellow}, Scope: domain.FlagScope{Tag: domain.FlagScopeSector}},
		{Kind: domain.FlagKind{Tag: domain.FlagKindGreen}, Scope: domain.FlagScope{Tag: domain.FlagScopeSector, Sector: 2}},
	}
	if err != nil || flags.globalYellow || !slices.Equal(flags.flags, want) {
		t.Errorf("sectores: %+v, %v", flags, err)
	}
	for _, shape := range []string{"3", "5", `"GPHASE_GREEN"`, "true", "[]", "{}", "null", "[2,3,4]", `["YELLOW"]`} {
		info, err := decodeSession([]byte(`{"gamePhase":` + shape + `,"sectorFlag":` + shape + `}`))
		if err != nil || info.globalYellow || len(info.flags) != 0 || info.kind != unknown {
			t.Errorf("forma %s: %+v, %v", shape, info, err)
		}
	}
	for _, body := range []string{
		"{}", "null", `{"windSpeed":{},"averagePathWetness":null}`,
		`{"windSpeed":{"velocity":0,"x":0,"y":0},"averagePathWetness":"0"}`,
		`{"windSpeed":{"velocity":0,"x":1,"y":0,"z":0},"averagePathWetness":-1}`,
		`{"windSpeed":{"velocity":1,"x":0,"y":0,"z":0},"averagePathWetness":0.2}`,
	} {
		info, err := decodeSession([]byte(body))
		if err != nil || info.calmWind || info.dryTrack {
			t.Errorf("%s: %+v, %v", body, info, err)
		}
	}
}

func TestBadResponseKeepsTheLastGoodValueUntilItAges(t *testing.T) {
	var c cache
	good := []byte(`[{"slotID":0,"carNumber":"7","vehicleName":"A"}]`)
	if err := c.acceptStandings(good, time.Second); err != nil {
		t.Fatal(err)
	}
	if err := c.acceptStandings([]byte(`[{"slotID":"x"}]`), 3*time.Second); err != errMalformed {
		t.Fatal(err)
	}
	tr := translator{rest: c}
	v := &vehicle{slot: 0, name: "A"}
	for _, step := range []struct {
		now, floor time.Duration
		number     string
		fresh      bool
	}{
		{3 * time.Second, 0, "7", true}, {3500 * time.Millisecond, 0, "7", false},
		{500 * time.Millisecond, 0, "7", false}, {2 * time.Second, 2 * time.Second, "", false},
	} {
		tr.floor = step.floor
		row, fresh := tr.carDetails(v, step.now)
		if row.number != step.number || fresh != step.fresh {
			t.Errorf("a %v: %q, %v", step.now, row.number, fresh)
		}
	}
	if err := c.acceptSession([]byte(`{"session":"PRACTICE"}`), time.Second); err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct {
		now, floor   time.Duration
		known, fresh bool
	}{{3 * time.Second, 0, true, true}, {5 * time.Second, 0, true, false}, {3 * time.Second, 2 * time.Second, false, false}} {
		info, fresh := c.sessionFor(step.now, step.floor)
		if (info != nil) != step.known || fresh != step.fresh {
			t.Errorf("sesión a %v: %v, %v", step.now, info, fresh)
		}
	}
	for now, alive := range map[time.Duration]bool{
		time.Second: true, time.Second + stallLimit - 1: true, time.Second + stallLimit: false, 999 * time.Millisecond: false,
	} {
		if got := c.sessionAlive(now, 0) != nil; got != alive {
			t.Errorf("sesión viva a %v: %v", now, got)
		}
	}
}

func testClient(server *httptest.Server) *restClient {
	return newRESTClient(uint16(server.Listener.Addr().(*net.TCPAddr).Port))
}

func TestStalledServerHitsTheRequestDeadline(t *testing.T) {
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	defer server.Close()
	defer close(release)
	client := testClient(server)
	defer client.client.CloseIdleConnections()
	started := time.Now()
	if body := client.fetch(t.Context(), standingsPath); body != nil {
		t.Fatalf("cuerpo: %q", body)
	}
	if waited := time.Since(started); waited < 700*time.Millisecond {
		t.Errorf("no agotó el plazo de 750 ms: %v", waited)
	}
}

func TestClosedPortGivesNoBody(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	client := testClient(server)
	server.Close()
	if body := client.fetch(t.Context(), sessionPath); body != nil {
		t.Errorf("cuerpo: %q", body)
	}
}

func TestTruncatedResponseGivesNoBody(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "100")
		_, _ = w.Write([]byte("[]"))
	}))
	defer server.Close()
	client := testClient(server)
	defer client.client.CloseIdleConnections()
	if body := client.fetch(t.Context(), standingsPath); body != nil {
		t.Errorf("cuerpo truncado aceptado: %q", body)
	}
}

// Sin recoger las rondas no se acumula nada: una petición cada vez, un solo
// informe pendiente y la goroutine termina al cerrar, también a media petición.
func TestPollerKeepsOneRequestAndTheLatestRound(t *testing.T) {
	var flying, worst, requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := flying.Add(1)
		defer flying.Add(-1)
		for old := worst.Load(); n > old && !worst.CompareAndSwap(old, n); old = worst.Load() {
		}
		requests.Add(1)
		if r.URL.Path == standingsPath {
			_, _ = w.Write([]byte(`[{"slotID":1,"carNumber":"7","vehicleName":"A"}]`))
		} else {
			_, _ = w.Write([]byte(`{"session":"RACE1"}`))
		}
	}))
	defer server.Close()
	p := startPoller(t.Context(), testClient(server), time.Millisecond)
	waitFor(t, func() bool { return requests.Load() >= 20 })
	if len(p.latest) > 1 || worst.Load() != 1 {
		t.Errorf("pendientes %d, simultáneas %d", len(p.latest), worst.Load())
	}
	var c cache
	if !p.take(time.Hour, &c) || len(c.standings) != 1 || c.session.kind != race {
		t.Errorf("ronda: %+v", c)
	}
	if c.standingsAt > c.sessionAt || c.sessionAt > time.Hour {
		t.Errorf("instantes %v, %v", c.standingsAt, c.sessionAt)
	}
	p.close()
	select {
	case <-p.done:
	default:
		t.Error("la goroutine sigue viva")
	}
}

func TestPollerDeliversARoundOnceAndCancelsInFlight(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()
	p := startPoller(t.Context(), testClient(server), time.Hour)
	waitFor(t, func() bool { return len(p.latest) == 1 })
	var c cache
	if p.take(time.Second, &c) || c.session != nil || c.standings != nil {
		t.Errorf("sin cuerpo no hay dato: %+v", c)
	}
	if len(p.latest) != 0 {
		t.Error("la ronda no se consume")
	}
	started := time.Now()
	p.close() // despierta la espera de una hora
	if time.Since(started) > time.Second {
		t.Error("cerrar esperó al intervalo")
	}

	release := make(chan struct{})
	var seen atomic.Bool
	stalled := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { seen.Store(true); <-release }))
	defer stalled.Close()
	defer close(release)
	ctx, cancel := context.WithCancel(t.Context())
	p = startPoller(ctx, testClient(stalled), time.Hour)
	waitFor(t, seen.Load)
	started = time.Now()
	cancel()
	p.close()
	if time.Since(started) >= 700*time.Millisecond {
		t.Error("cerrar esperó al plazo de la petición")
	}
}

func waitFor(t testing.TB, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !done(); runtime.Gosched() {
		if time.Now().After(deadline) {
			t.Fatal("la condición no llegó")
		}
		time.Sleep(time.Millisecond)
	}
}

// Sin respuesta útil la espera se dobla hasta el tope: no se martillea al juego.
func TestPollerBacksOffWhileTheGameDoesNotAnswer(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()
	p := startPoller(t.Context(), testClient(server), time.Millisecond)
	time.Sleep(300 * time.Millisecond)
	p.close()
	// Esperas de 2, 4, 8… ms: nueve rondas caben en 300 ms; sin doblar, cientos.
	if n := requests.Load(); n < 4 || n > 20 {
		t.Errorf("peticiones: %d", n)
	}
}
