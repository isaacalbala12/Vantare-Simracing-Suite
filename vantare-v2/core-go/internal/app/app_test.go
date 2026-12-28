package app

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"vantare/core/internal/acc"
	"vantare/core/internal/auto"
	"vantare/core/internal/ipc"
	"vantare/core/internal/ipc/pipe"
)

func TestParseArgs(t *testing.T) {
	args, err := ParseArgs(strings.Fields("--replay c.tar.gz"))
	if err != nil || args != (Args{Replay: "c.tar.gz", Speed: 1, Simulator: "lmu"}) {
		t.Fatalf("%+v %v", args, err)
	}
	args, err = ParseArgs(strings.Fields("--pipe p --replay f.bin --build 1.3.0.0 --velocidad 2.5 --series-dir d"))
	want := Args{Replay: "f.bin", Build: "1.3.0.0", HasBuild: true, Speed: 2.5, Pipe: "p", Simulator: "lmu", SeriesDir: "d"}
	if err != nil || !reflect.DeepEqual(args, want) {
		t.Fatalf("%+v %v", args, err)
	}
	// Sin --simulator, en vivo se lee el juego abierto; con él, se fuerza.
	for source, simulator := range map[string]string{"--live": "", "--live --simulator lmu": "lmu",
		"--live --simulator acc": "acc", "--replay a.tar.gz --simulator acc": "acc", "--replay a.tar.gz": "lmu"} {
		if got, err := ParseArgs(strings.Fields(source)); err != nil || got.Simulator != simulator {
			t.Fatal(source, got.Simulator, err)
		}
	}
	for _, bad := range []string{
		"", "--live --replay x", "--live --velocidad 2", "--live --build 1.3.0.0", "--replay",
		"--replay x --velocidad 0", "--replay x --velocidad -1", "--replay x --velocidad nan",
		"--replay x --velocidad inf", "--replay x --velocidad 1001", "--replay x --velocidad mucho",
		"--replay x --rapido", "--live --simulator unknown", "--live --simulator auto", "--replay a --simulator acc --build 1.7",
		"--live --series-dir", "--live --series-dir --pipe p", "--live --series-dir a --series-dir b",
		"--live --managed-rights --managed-rights",
	} {
		if _, err := ParseArgs(strings.Fields(bad)); err == nil {
			t.Errorf("aceptó %q", bad)
		}
	}
}

func TestPollWaitFollowsTheSourceClock(t *testing.T) {
	cases := []struct {
		next, elapsed time.Duration
		has, idle     bool
		speed         float64
		want          time.Duration
	}{
		{maxWait, 0, true, false, 2, maxWait / 2},
		{time.Second, 0, true, false, 1, maxWait},
		{idleWait, maxWait, true, true, 1, 0},
		{0, 0, false, true, 1, idleWait},
		{0, 0, false, false, 1, 0},
	}
	for _, c := range cases {
		if got := pollWait(c.next, c.has, c.elapsed, c.speed, c.idle); got != c.want {
			t.Errorf("%+v: %v", c, got)
		}
	}
}

func TestReadNonce(t *testing.T) {
	frame := func(body string) *bytes.Reader {
		return bytes.NewReader(append(binary.LittleEndian.AppendUint32(nil, uint32(len(body))), body...))
	}
	nonce := strings.Repeat("0a", 32)
	if got, err := ReadNonce(frame(`{"nonce":"` + nonce + `"}`)); err != nil || got != nonce {
		t.Fatal(got, err)
	}
	for _, bad := range []string{
		`{"nonce":"` + strings.Repeat("0A", 32) + `"}`,
		`{"nonce":"` + nonce + `0"}`,
		`{"nonce":"` + nonce + `","otro":1}`,
		`{}`,
	} {
		if _, err := ReadNonce(frame(bad)); err == nil {
			t.Errorf("aceptó %s", bad)
		}
	}
}

// photos se suscribe a la tubería y devuelve fotos con secuencia creciente. El
// arranque tarda lo que tarde en abrir la grabación: se espera a la tubería
// mientras el núcleo (served) siga vivo, sin plazo propio.
func photos(t *testing.T, name string, n int, served <-chan error, simulator string, cars int) {
	t.Helper()
	stop, err := pipe.NewEvent()
	if err != nil {
		t.Fatal(err)
	}
	defer stop.Close()
	var client *pipe.Pipe
	for client == nil {
		if client, err = pipe.Connect(name, stop, time.Second); err == nil {
			break
		}
		select {
		case served := <-served:
			t.Fatalf("el núcleo terminó sin abrir la tubería: %v (%v)", served, err)
		case <-time.After(20 * time.Millisecond):
		}
	}
	defer client.Close()
	client.SetTimeout(5 * time.Second)
	hello := ipc.HelloMessage{MinVersion: ipc.DTOVersion, MaxVersion: ipc.DTOVersion}
	if err := ipc.WriteMessage(client, ipc.Message{Hello: &hello}); err != nil {
		t.Fatal(err)
	}
	last := uint64(0)
	for n > 0 {
		message, err := ipc.ReadMessage(client)
		if err != nil {
			t.Fatal(err)
		}
		if s := message.Snapshot; s != nil {
			if s.Sequence <= last || string(s.Origin.Source.Simulator) != simulator || len(s.State.Cars) != cars {
				t.Fatalf("foto %d tras %d, %d coches", s.Sequence, last, len(s.State.Cars))
			}
			last = s.Sequence
			n--
		}
	}
}

// El núcleo completo publica el corpus por la tubería real, con derechos y
// eventos, y al cancelar suelta todo: se puede volver a arrancar igual.
func TestServeReplayOverThePipeAndReleasesEverything(t *testing.T) {
	t.Setenv("VANTARE_NATIVE_DATA_ROOT", t.TempDir())
	name := fmt.Sprintf("vantare-app-test-%d", os.Getpid())
	args := Args{Replay: "../../../testdata/rust-port/lmu47-high-rate-60s.tar.gz", Speed: 1, Simulator: "lmu", Pipe: name}
	for _, product := range []*Product{nil, {}, {}} {
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() { done <- Serve(ctx, args, product) }()
		photos(t, name, 5, done, "lmu", 47)
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("el núcleo no cerró")
		}
	}
}

// --simulator acc llega a las fotos con la captura de ACC (un solo coche).
func TestServeACCReplayOverThePipe(t *testing.T) {
	t.Setenv("VANTARE_NATIVE_DATA_ROOT", t.TempDir())
	name := fmt.Sprintf("vantare-app-acc-test-%d", os.Getpid())
	args := Args{Replay: "../../../testdata/acc/acc-sesion-udp-20260929.tar.gz", Speed: 1, Simulator: "acc", Pipe: name}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, args, nil) }()
	photos(t, name, 5, done, "acc", 1)
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("el núcleo no cerró")
	}
}

// En vivo no se abre nada del juego hasta el primer sondeo.
func TestOpenLivePicksTheSimulator(t *testing.T) {
	automatic, _, err := open(context.Background(), Args{Live: true, Speed: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer automatic.Close()
	if _, ok := automatic.(*auto.Auto); !ok {
		t.Fatalf("%T", automatic)
	}
	adapter, speed, err := open(context.Background(), Args{Live: true, Simulator: "acc", Speed: 1})
	if err != nil || speed != 1 {
		t.Fatal(speed, err)
	}
	defer adapter.Close()
	if _, ok := adapter.(*acc.Acc); !ok {
		t.Fatalf("%T", adapter)
	}
}

func TestServeFailsWithoutItsSource(t *testing.T) {
	err := Serve(context.Background(), Args{Replay: "no-existe.tar.gz", Speed: 1, Simulator: "lmu", Pipe: "vantare-app-none"}, nil)
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
}

func TestMeasurementModeIsRejectedBeforeIO(t *testing.T) {
	for _, value := range []string{"", "no-publish"} {
		t.Setenv("VANTARE_MEASUREMENT_MODE", value)
		err := Serve(context.Background(), Args{Replay: "no-existe.tar.gz", Simulator: "lmu"}, &Product{})
		if err == nil || !strings.Contains(err.Error(), "VANTARE_MEASUREMENT_MODE") {
			t.Fatal(value, err)
		}
	}
}
