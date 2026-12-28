package acc

// Datos ajenos: protocolo, capturas y configuración.

import (
	"encoding/binary"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf16"
)

func newRand() *rand.Rand { return rand.New(rand.NewPCG(1, 2)) }

func datagrams() map[string][]byte {
	g := &generator{r: newRand()}
	sent := func(build func()) []byte {
		g.udp.Reset()
		build()
		return slices.Clone(g.udp.Bytes()[12:])
	}
	return map[string][]byte{
		"registro": ack(1, 1), "sesión": sent(g.sessionUpdate), "coche": carAt(2), "lista": listOf(1, 1, 2),
		"entrada": sent(g.entry), "pista": sent(func() { g.trackData(1) }),
		"suceso": {7, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0},
	}
}

func TestProtocolRejectsAnythingThatDoesNotFit(t *testing.T) {
	for name, whole := range datagrams() {
		if _, err := parse(whole); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		for n := range len(whole) {
			if _, err := parse(whole[:n]); err == nil {
				t.Errorf("%s: aceptado cortado a %d de %d bytes", name, n, len(whole))
			}
		}
		if _, err := parse(append(slices.Clone(whole), 0)); err == nil {
			t.Errorf("%s: aceptado con bytes de más", name)
		}
	}
	sectors := carAt(2)
	at := len(sectors) - 3*13 + 8 // número de sectores de la primera vuelta
	sectors[at] = 4
	tooMany := make([]int, maxCars+1)
	for i := range tooMany {
		tooMany[i] = i
	}
	for name, bad := range map[string][]byte{
		"tipo":       {99},
		"sectores":   sectors,
		"105 coches": listOf(1, tooMany...),
		"repetido":   listOf(1, 3, 3),
	} {
		if _, err := parse(bad); err == nil {
			t.Errorf("%s: aceptado", name)
		}
	}
}

func TestTooManyCarsAndForeignConnectionsAreRejected(t *testing.T) {
	tr := newTranslator(0)
	for i := range maxCars {
		if _, err := tr.udp(carAt(i), 0); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := tr.udp(carAt(maxCars), 0); err == nil || len(tr.cars) != maxCars {
		t.Fatalf("%v, %d coches", err, len(tr.cars))
	}
	if _, err := tr.udp(listOf(9, 1), 0); err == nil || tr.hasList {
		t.Fatal("lista de una conexión no registrada")
	}
}

func TestDriverIdentitiesAreBoundedAndNamesSanitized(t *testing.T) {
	tr := newTranslator(0)
	for i := range 3 * identityBudget {
		tr.driver(strings.Repeat("a", i%2000+1))
	}
	if len(tr.drivers) > identityBudget {
		t.Fatalf("%d identidades", len(tr.drivers))
	}
	r := &reader{b: append([]byte{8, 0}, "Lo\u202epez"...)}
	if got := r.text(); got != "Lopez" {
		t.Fatalf("%q", got)
	}
}

// Los códigos son los del manual de Kunos; el jugador de la captura real es el
// 30 (bmw_m4_gt3 en su página static). Uno desconocido no se inventa.
func TestCarModels(t *testing.T) {
	for code, want := range map[byte]string{
		0: "Porsche 991 GT3 R", 30: "BMW M4 GT3", 36: "Ford Mustang GT3", 61: "Porsche 718 Cayman GT4",
		86: "Porsche 935", 37: "", 54: "", 81: "", 255: "",
	} {
		tr := newTranslator(0)
		entry := entryOf(2, "Ana")
		entry[3] = code
		for _, d := range [][]byte{ack(1, 1), listOf(1, 2), carAt(2), entry} {
			if _, err := tr.udp(d, 0); err != nil {
				t.Fatal(err)
			}
		}
		if got := tr.observedCar(2, 0).Vehicle; got != want {
			t.Errorf("modelo %d: %q", code, got)
		}
	}
}

func record(kind byte, packet uint32, at time.Duration, page []byte) []byte {
	out := binary.LittleEndian.AppendUint32([]byte{kind}, packet)
	out = binary.LittleEndian.AppendUint64(out, uint64(at))
	return append(out, page...)
}

func TestBrokenCapturesFailClosed(t *testing.T) {
	static := make([]byte, 820)
	putWide(static, 0, "1.9")
	putWide(static, 30, "1.10")
	good := record(pageStatic, 0, 0, static)
	path := filepath.Join(t.TempDir(), "c.tar.gz")
	open := func(shm, udp []byte, hash string) (*Replay, error) {
		writeCapture(t, path, shm, udp, hash)
		r, err := OpenReplay(path)
		if err == nil {
			t.Cleanup(func() { _ = r.Close() })
		}
		return r, err
	}
	if _, err := open(good, nil, strings.Repeat("0", 64)); err == nil {
		t.Error("hash falso admitido")
	}
	writeCapture(t, path, good, nil, "")
	whole, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	whole[len(whole)-8] ^= 1
	if err := os.WriteFile(path, whole, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenReplay(path); err == nil {
		t.Error("CRC roto admitido")
	}
	if _, err := open(good[:13], nil, ""); err == nil {
		t.Error("registro truncado admitido")
	}
	if _, err := open(record(9, 0, 0, static), nil, ""); err == nil {
		t.Error("tipo de página desconocido admitido")
	}
	truncated := binary.LittleEndian.AppendUint32(nil, 1)
	truncated = append(binary.LittleEndian.AppendUint64(truncated, 1), 3) // coche truncado
	backwards := append(record(pageStatic, 0, 10, static), record(pageStatic, 1, 0, static)...)
	for name, capture := range map[string][2][]byte{"UDP corrupto": {good, truncated}, "tiempo hacia atrás": {backwards, nil}} {
		r, err := open(capture[0], capture[1], "")
		if err != nil {
			t.Fatal(name, err)
		}
		var failed error
		for range 3 {
			if _, _, err := r.Poll(time.Second); err != nil {
				failed = err
			}
		}
		if _, _, err := r.Poll(time.Second); failed == nil || err == nil {
			t.Errorf("%s: %v y después %v", name, failed, err)
		}
	}
	// Una muestra rasgada se descarta y se cuenta.
	r, err := open(record(pagePhysics, 42, 0, make([]byte, 800)), nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok, err := r.Poll(0); ok || err != nil || r.Discarded() != 1 {
		t.Fatalf("%v %v %d", ok, err, r.Discarded())
	}
}

func TestConfig(t *testing.T) {
	asUTF16 := func(s string) []byte {
		var out []byte
		for _, u := range utf16.Encode([]rune(s)) {
			out = binary.LittleEndian.AppendUint16(out, u)
		}
		return out
	}
	for _, key := range []string{"udpListenerPort", "updListenerPort"} {
		text := `{"` + key + `":9000,"connectionPassword":"test"}`
		for _, b := range [][]byte{[]byte(text), []byte("\ufeff" + text), asUTF16(text), asUTF16("\ufeff" + text)} {
			c, err := parseConfig(b)
			if err != nil || c != (config{9000, "test"}) {
				t.Fatalf("%q: %+v %v", b, c, err)
			}
		}
	}
	m, err := registrationMessage(config{9000, "test"})
	want := append([]byte{1, 4, 12, 0}, "vantare-core\x04\x00test\x64\x00\x00\x00\x00\x00"...)
	if err != nil || !slices.Equal(m, want) {
		t.Fatalf("%v %v", m, err)
	}
	for _, bad := range []string{"", "{invalid}", `{"udpListenerPort":0}`, `{"udpListenerPort":70000}`,
		`{"udpListenerPort":"9000"}`, `{"connectionPassword":"x"}`, "{\x00}", "\xff\xfe{", `[]`} {
		if _, err := parseConfig([]byte(bad)); err == nil {
			t.Errorf("admitido %q", bad)
		}
	}
	path := filepath.Join(t.TempDir(), "grande.json")
	if err := os.WriteFile(path, make([]byte, maxConfigBytes+1), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readConfig(path); err == nil {
		t.Error("configuración sin tope")
	}
}

// FuzzFrames: datagramas y páginas ajenos, sin pánico ni memoria sin límite.
func FuzzFrames(f *testing.F) {
	for _, d := range datagrams() {
		f.Add(d, []byte{1, 0, 0, 0, 2, 0, 0, 0})
	}
	f.Fuzz(func(t *testing.T, datagram, noise []byte) {
		tr := newTranslator(0)
		static := make([]byte, 820)
		putWide(static, 0, "1.9")
		putWide(static, 30, "1.10")
		if _, err := tr.shm(pageStatic, static, 0); err != nil {
			t.Fatal(err)
		}
		_, _ = tr.udp(ack(1, 1), 0)
		_, _ = tr.udp(listOf(1, 0, 1, 2), 0)
		for step, at := 0, time.Duration(0); step < 4; step, at = step+1, at+300*ms {
			_, _ = tr.udp(datagram, at)
			for kind, size := range pageSizes {
				page := make([]byte, size)
				for i := 0; len(noise) > 0 && i < size; i += len(noise) {
					copy(page[i:], noise)
				}
				if kind == pageStatic {
					copy(page, static[:60])
				} else {
					binary.LittleEndian.PutUint32(page, uint32(step+1))
				}
				_, _ = tr.shm(kind, page, at)
			}
			tr.observe(at)
			tr.needsRefresh(at, at+time.Second)
		}
		if len(tr.cars) > maxCars || len(tr.entries) > maxCars {
			t.Fatal("parrilla sin tope")
		}
		_, _ = tr.shm(pageGraphics, noise, 0)
	})
}
