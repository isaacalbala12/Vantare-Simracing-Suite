package acc

// Captura sintética y determinista para las ramas que la grabación real no pisa:
// pausa, repetición, banderas, sanciones, lluvia, carrera, reinicios de sesión,
// relevos, adelantamientos a medias y caducidades. La referencia Rust se ejecuta
// sobre los mismos bytes.

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"testing"
	"time"
	"unicode/utf16"

	"vantare/core/internal/domain"
	"vantare/core/internal/ipc"
)

// rustSyntheticSHA256 lo da la referencia Rust sobre la captura de writeSynthetic,
// con la misma cuenta que rustAdapterSHA256.
const rustSyntheticSHA256 = "626e9c0d6c5bd3007513764ba1d6d52bda40b8a0de98b7aaf5024ad5bf2bb94a"

type generator struct {
	r        *rand.Rand
	at       time.Duration
	shm, udp bytes.Buffer
	packet   uint32
	clock    float64 // reloj de vuelta, para que haya velocidades
	elapsed  float64
	session  struct {
		kind, index, track int
		phase              byte
	}
	teleport float64
}

func (g *generator) pick(n int) int         { return g.r.IntN(n) }
func (g *generator) chance(n int) bool      { return g.r.IntN(n) == 0 }
func (g *generator) real(n float64) float32 { return float32(g.r.Float64() * n) }

// value es casi siempre un número normal y a veces uno imposible.
func (g *generator) value(low, high float64) float32 {
	switch g.pick(40) {
	case 0:
		return float32(math.NaN())
	case 1:
		return float32(math.Inf(1))
	case 2:
		return -1e9
	case 3:
		return 0
	}
	return float32(low + g.r.Float64()*(high-low))
}

func (g *generator) ms() int32 {
	switch g.pick(8) {
	case 0:
		return 0
	case 1:
		return -1
	case 2:
		return math.MaxInt32
	}
	return int32(80_000 + g.pick(60_000))
}

func putI(b []byte, at int, v int32)   { binary.LittleEndian.PutUint32(b[at:], uint32(v)) }
func putF(b []byte, at int, v float32) { binary.LittleEndian.PutUint32(b[at:], math.Float32bits(v)) }

func putWide(b []byte, at int, s string) {
	for i, u := range utf16.Encode([]rune(s)) {
		binary.LittleEndian.PutUint16(b[at+2*i:], u)
	}
}

func (g *generator) page(kind int, b []byte) {
	var h [13]byte
	h[0] = byte(kind)
	if kind != pageStatic {
		copy(h[1:5], b[:4])
		if g.chance(200) {
			h[1]++ // página rasgada
		}
	}
	binary.LittleEndian.PutUint64(h[5:], uint64(g.at))
	g.shm.Write(h[:])
	g.shm.Write(b)
}

func (g *generator) datagram(b []byte) {
	var h [12]byte
	binary.LittleEndian.PutUint32(h[:4], uint32(len(b)))
	binary.LittleEndian.PutUint64(h[4:], uint64(g.at))
	g.udp.Write(h[:])
	g.udp.Write(b)
}

var tracks = []string{"monza", "spa", "nürburgring"}

func (g *generator) static() {
	b := make([]byte, 820)
	putWide(b, 0, "1.9")
	putWide(b, 30, "1.10")
	putWide(b, 134, tracks[g.session.track])
	putWide(b, 200, "Ana")
	putWide(b, 266, []string{"Prueba", "Pr\u202eueba", "Zoë"}[g.pick(3)])
	g.page(pageStatic, b)
}

func (g *generator) physics() {
	b := make([]byte, 800)
	if g.chance(60) {
		putI(b, 0, int32(g.packet))
		g.page(pagePhysics, b) // pausa: todo a cero menos el packetId
		return
	}
	if !g.chance(15) {
		g.packet++
	}
	putI(b, 0, int32(g.packet))
	putF(b, 4, g.value(-0.1, 1.1))
	putF(b, 8, g.value(-0.1, 1.1))
	putF(b, 364, g.value(-0.1, 1.1))
	putF(b, 24, g.value(-1.2, 1.2))
	putF(b, 28, g.value(-5, 320))
	putI(b, 16, int32(g.pick(14)-2))
	putI(b, 20, int32(g.pick(9500)-200))
	putI(b, 248, int32(g.pick(4)-1))
	putF(b, 208, g.value(-3.2, 3.2))
	putF(b, 288, g.value(-10, 45))
	putF(b, 292, g.value(-10, 60))
	g.page(pagePhysics, b)
}

func (g *generator) position(car int) (float32, float32) {
	x := g.clock*40 + float64(car)*10 + g.teleport
	return float32(x), float32(float64(car) * 3)
}

func (g *generator) graphics() {
	b := make([]byte, 1588)
	if !g.chance(15) {
		g.packet++
	}
	putI(b, 0, int32(g.packet))
	status := int32(2)
	if g.chance(12) {
		status = int32(g.pick(5)) // parada, repetición, directo, pausa y desconocido
	}
	putI(b, 4, status)
	putI(b, 8, int32(g.session.kind))
	putI(b, 1320, int32(g.session.index))
	putI(b, 132, int32(g.pick(30)-1))
	putI(b, 136, int32(g.pick(9)))
	clock := int32(g.clock * 1000)
	if g.chance(30) {
		clock = math.MaxInt32
	}
	putI(b, 140, clock)
	putI(b, 144, g.ms())
	putI(b, 148, g.ms())
	putF(b, 152, g.value(-1000, 3_600_000))
	for _, at := range []int{160, 1236} {
		if g.chance(10) {
			putI(b, at, int32(g.pick(4)-1))
		}
	}
	putI(b, 164, int32(g.pick(5)-1))
	for slot := range 8 {
		x, y := g.position(slot)
		if g.chance(50) {
			x = float32(math.NaN())
		}
		putF(b, 256+slot*12, x)
		putF(b, 264+slot*12, y)
		putI(b, 976+slot*4, int32((slot+g.session.index)%8))
	}
	player := int32(3)
	if g.chance(20) {
		player = int32(g.pick(14) - 2)
	}
	putI(b, 1216, player)
	putF(b, 248, g.value(-0.1, 1.1))
	if g.chance(4) {
		putI(b, 1224, int32(g.pick(11)-1))
	}
	putI(b, 1228, int32(g.pick(25)-2))
	if g.chance(3) {
		putF(b, 1220, g.value(-1, 30))
	}
	putF(b, 1248, g.value(-1, 20))
	putF(b, 1284, g.value(-1, 5))
	delta := int32(g.pick(20_000) - 10_000)
	switch g.pick(10) {
	case 0:
		delta = math.MaxInt32
	case 1:
		delta = 0
	}
	putI(b, 1360, delta)
	putI(b, 1396, g.ms())
	putI(b, 1400, int32(g.pick(3)-1))
	putF(b, 1412, g.value(-1, 40))
	for at := 1500; at <= 1528; at += 4 {
		if g.chance(12) {
			putI(b, at, 1)
		}
	}
	putI(b, 1560, int32(g.pick(3)))
	gap := int32(g.pick(5000) - 100)
	if g.chance(10) {
		gap = math.MaxInt32
	}
	putI(b, 1580, gap)
	g.page(pageGraphics, b)
}

type message []byte

func (m *message) u8(v int)      { *m = append(*m, byte(v)) }
func (m *message) u16(v int)     { *m = binary.LittleEndian.AppendUint16(*m, uint16(v)) }
func (m *message) i32(v int32)   { *m = binary.LittleEndian.AppendUint32(*m, uint32(v)) }
func (m *message) f32(v float32) { m.i32(int32(math.Float32bits(v))) }
func (m *message) text(s string) { m.u16(len(s)); *m = append(*m, s...) }

func (g *generator) lap(m *message, total int32, splits int) {
	m.i32(total)
	m.i32(0)
	m.u8(splits)
	for range splits {
		m.i32(g.ms())
	}
	m.i32(0)
}

func (g *generator) registration(id int) {
	m := message{1}
	m.i32(int32(id))
	m.u8(1)
	m.u8(0)
	m.text("")
	g.datagram(m)
}

func (g *generator) sessionUpdate() {
	if !g.chance(20) {
		g.elapsed += g.r.Float64()
	}
	if g.chance(400) {
		g.elapsed /= 2 // reinicio: el reloj retrocede
	}
	if g.chance(30) {
		g.session.phase = byte(g.pick(10))
	}
	m := message{2}
	m.u16(1)
	m.u16(g.session.index)
	m.u8([]int{0, 4, 10, 7}[g.session.kind%4])
	m.u8(int(g.session.phase))
	m.f32(g.value(g.elapsed*1000, g.elapsed*1000))
	m.f32(g.value(-10, 3_600_000))
	m.i32(0)
	for range 3 {
		m.text("x")
	}
	replay := g.pick(2)
	m.u8(replay)
	if replay > 0 {
		m.i32(0)
		m.i32(0)
	}
	m.i32(0)
	m.u8(g.pick(40))
	m.u8(g.pick(60))
	m.u8(0)
	m.u8(g.pick(13))
	m.u8(g.pick(13))
	g.lap(&m, g.ms(), g.pick(4))
	g.datagram(m)
}

func (g *generator) car() {
	index := g.pick(8)
	drivers := 1 + index%3
	if g.chance(50) {
		drivers++
	}
	x, y := g.position(index)
	if g.chance(60) {
		x += 500 // teletransporte
	}
	m := message{3}
	m.u16(index)
	driver := 0
	if g.chance(100) {
		driver = g.pick(4)
	}
	m.u16(driver)
	m.u8(drivers)
	m.u8(3)
	m.f32(x)
	m.f32(y)
	m.f32(g.value(-3.2, 3.2))
	location := 1
	if g.chance(10) {
		location = g.pick(6)
	}
	m.u8(location)
	m.u16(100)
	position, cup := index+1, index/2+1
	if g.chance(6) {
		position, cup = g.pick(10), g.pick(5) // adelantamiento a medias
	}
	m.u16(position)
	m.u16(cup)
	m.u16(0)
	m.f32(g.value(-0.05, 1.05))
	m.u16(g.pick(20))
	m.i32(0)
	g.lap(&m, g.ms(), g.pick(4))
	g.lap(&m, g.ms(), g.pick(4))
	current := int32(g.clock * 1000)
	if g.chance(30) {
		current = g.ms()
	}
	g.lap(&m, current, g.pick(4))
	g.datagram(m)
}

func (g *generator) entryList(connection int) {
	m := message{4}
	m.i32(int32(connection))
	first := 0
	if g.chance(20) {
		first = 2 // dos coches se van
	}
	m.u16(8 - first)
	for i := first; i < 8; i++ {
		m.u16(i)
	}
	g.datagram(m)
}

func (g *generator) entry() {
	index := g.pick(9)
	m := message{6}
	m.u16(index)
	m.u8(1)
	m.text("Equipo")
	number := int32(index * 11)
	if g.chance(20) {
		number = -1
	}
	m.i32(number)
	m.u8(index % 7)
	m.u8(0)
	m.u16(0)
	drivers := 1 + index%3
	m.u8(drivers)
	for d := range drivers {
		m.text([]string{"Ana", "José", "Li\u200b", "Zoë"}[(index+d)%4])
		m.text(fmt.Sprintf("Piloto %d", index*3+d))
		m.text("ABC")
		m.u8(0)
		m.u16(0)
	}
	g.datagram(m)
}

func (g *generator) trackData(connection int) {
	m := message{5}
	m.i32(int32(connection))
	m.text(tracks[g.session.track])
	m.i32(int32(g.session.track))
	meters := int32(5793 + g.session.track)
	if g.chance(30) {
		meters = 0
	}
	m.i32(meters)
	m.u8(1)
	m.text("set")
	m.u8(1)
	m.text("camara")
	m.u8(1)
	m.text("hud")
	g.datagram(m)
}

// writeSynthetic deja en path una captura vantare.acc-temporal-v1.
func writeSynthetic(t testing.TB, path string) {
	g := &generator{r: rand.New(rand.NewPCG(3049, 2026))}
	connection := 1
	g.static()
	g.registration(connection)
	g.entryList(connection)
	for step := range 40_000 {
		advance := time.Duration(1+g.pick(40)) * time.Millisecond
		if g.chance(150) {
			advance = time.Duration(250+g.pick(1500)) * time.Millisecond
		}
		g.at += advance
		g.clock += advance.Seconds()
		if g.clock > 130 || g.chance(2000) {
			g.clock = 0
		}
		if g.chance(2500) {
			g.teleport += 300
		}
		if g.chance(3000) {
			switch g.pick(4) {
			case 0:
				g.session.kind = []int{0, 1, 2, 3, 8}[g.pick(5)]
			case 1:
				g.session.index = g.pick(3)
			case 2:
				g.session.track = g.pick(3)
				g.static()
			case 3:
				g.static()
			}
		}
		switch n := g.pick(100); {
		case n < 20:
			g.physics()
		case n < 34:
			g.graphics()
		case n < 74:
			g.car()
		case n < 80:
			g.sessionUpdate()
		case n < 90:
			g.entry()
		case n < 94:
			g.entryList(connection)
		case n < 97:
			g.trackData(connection)
		case n < 99 && step%7 == 0:
			connection = 1 + g.pick(3)
			g.registration(connection)
		default:
			g.datagram(message{7, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0})
		}
	}
	writeCapture(t, path, g.shm.Bytes(), g.udp.Bytes(), "")
}

// writeCapture empaqueta los miembros; badHash sustituye el hash de shm.bin.
func writeCapture(t testing.TB, path string, shm, udp []byte, badHash string) {
	t.Helper()
	digest := func(b []byte) string { sum := sha256.Sum256(b); return hex.EncodeToString(sum[:]) }
	shmHash := digest(shm)
	if badHash != "" {
		shmHash = badHash
	}
	manifest := fmt.Sprintf(`{"schema":"vantare.acc-temporal-v1","smVersion":"1.9","sha256":{"shm.bin":"%s","udp.bin":"%s"}}`, shmHash, digest(udp))
	var out bytes.Buffer
	gz := gzip.NewWriter(&out)
	archive := tar.NewWriter(gz)
	for _, member := range []struct {
		name string
		body []byte
	}{{"shm.bin", shm}, {"udp.bin", udp}, {"manifest.json", []byte(manifest)}} {
		if err := archive.WriteHeader(&tar.Header{Name: member.name, Mode: 0o600, Size: int64(len(member.body)), Format: tar.FormatUSTAR}); err != nil {
			t.Fatal(err)
		}
		if _, err := archive.Write(member.body); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, out.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestSyntheticCaptureMatchesRust(t *testing.T) {
	AsRust(t)
	path := os.Getenv("ACC_SINTETICA")
	if path == "" {
		path = filepath.Join(t.TempDir(), "sintetica.tar.gz")
	}
	writeSynthetic(t, path)
	replay, err := OpenReplay(path)
	if err != nil {
		t.Fatal(err)
	}
	defer replay.Close()
	oracle := oracleLines(t, "ACC_ORACULO_SINTETICO")
	total := sha256.New()
	var line []byte
	seen := map[string]bool{}
	count, different := 0, 0
	for at, more := replay.NextRecordedAt(); more; at, more = replay.NextRecordedAt() {
		o, ok, err := replay.Poll(at)
		if err != nil {
			t.Fatalf("observación %d: %v", count, err)
		}
		if !ok {
			continue
		}
		count++
		branches(seen, &o)
		withoutVehicle(t, &o.State)
		snapshot := domain.Snapshot{Origin: o.Origin, State: o.State}
		line = ipc.AppendSnapshot(line[:0], &snapshot, ipc.All())
		total.Write(line)
		total.Write([]byte{'\n'})
		different += oracle.check(t, count, line, different)
	}
	t.Logf("%d observaciones, %d distintas de Rust, ramas %d", count, different, len(seen))
	// La captura tiene que pisar de verdad lo que la grabación real no pisa.
	for _, branch := range []string{"waiting", "live", "paused", "stale", "replay", "race", "other", "interrupted",
		"finished", "preparing", "flag_sector", "flag_car", "penalty_estimated", "velocity_player", "velocity_rival",
		"position_estimated", "position_stale", "session_restarted", "rain_unknown"} {
		if !seen[branch] {
			t.Errorf("la captura sintética no pisa %s", branch)
		}
	}
	if got := hex.EncodeToString(total.Sum(nil)); got != rustSyntheticSHA256 {
		t.Fatalf("SHA-256 de las %d observaciones: %s", count, got)
	}
}

func branches(seen map[string]bool, o *domain.Observation) {
	s := &o.State
	seen[[]string{"waiting", "live", "paused", "stale", "lost"}[s.SourceState]] = true
	if s.DrivingSituation == domain.DrivingSituationReplay {
		seen["replay"] = true
	}
	if s.Session.ID > 3 {
		seen["session_restarted"] = true
	}
	if kind, ok := s.Session.Kind.Current(); ok {
		switch kind.Tag {
		case domain.SessionKindRace:
			seen["race"] = true
		case domain.SessionKindOther:
			seen["other"] = true
		}
	}
	if state, ok := s.Session.State.Current(); ok {
		seen[[]string{"preparing", "running", "interrupted", "finished"}[state]] = true
	}
	if s.Player != nil && s.Session.Weather.Rain.Level == domain.QualityUnavailable {
		seen["rain_unknown"] = true
	}
	for _, f := range s.Flags.Value {
		switch f.Scope.Tag {
		case domain.FlagScopeSector:
			seen["flag_sector"] = true
		case domain.FlagScopeCar:
			seen["flag_car"] = true
		}
	}
	for _, c := range s.Cars {
		player := s.Player != nil && c.ID == s.Player.Car
		if c.VelocityMps.Level == domain.QualityEstimated {
			if player {
				seen["velocity_player"] = true
			} else {
				seen["velocity_rival"] = true
			}
		}
		if c.PendingPenalties.Level == domain.QualityEstimated {
			seen["penalty_estimated"] = true
		}
		switch c.Position.Level {
		case domain.QualityEstimated:
			seen["position_estimated"] = true
		case domain.QualityStale:
			seen["position_stale"] = true
		}
	}
}
