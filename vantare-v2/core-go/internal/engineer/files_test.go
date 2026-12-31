package engineer

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"vantare/core/internal/domain"
	"vantare/core/internal/flows"
	"vantare/core/internal/ipc"
)

func wav(seconds int) []byte { return wavBytes(32000 * seconds) }

func wavBytes(size int) []byte {
	le := binary.LittleEndian
	b := append([]byte("RIFF"), le.AppendUint32(nil, uint32(size+36))...)
	b = append(b, "WAVEfmt "...)
	b = le.AppendUint32(b, 16)
	b = le.AppendUint16(le.AppendUint16(b, 1), 1)
	b = le.AppendUint32(le.AppendUint32(b, 16000), 32000)
	b = le.AppendUint16(le.AppendUint16(b, 2), 16)
	b = le.AppendUint32(append(b, "data"...), uint32(size))
	return append(b, make([]byte, size)...)
}

func noMP3(string) (time.Duration, error) { return 0, errBadWav }

func kind(t *testing.T, root string, locale Locale) string {
	t.Helper()
	_, _, _, err := resolveClip(root, locale, FuelOne, noMP3)
	if err == nil {
		return ""
	}
	return errorKind(err)
}

// Claves obtenidas en su día del Go anterior: la caché ya generada sigue valiendo.
func TestCacheKeysAndGoCatalog(t *testing.T) {
	for _, c := range [][4]string{
		{"es", "ef_dora", "Queda un litro", "548efa3ffeefef2900d83b32b51d0b099f96f2d273845432e236e41e8f784e17"},
		{"en", "af_bella", "Car left", "b02f71a4c58e0828fc4cb2d21a086794df273b40b14d6e9c53063c16d32c4fd8"},
		{"it", "if_sara", "Rimane metà serbatoio", "c947cb1ee85436503cc4ed10fce6070f46593f42039c29420ed5c8d775261c00"},
		{"pt-BR", "pf_dora", "Volta concluída", "5c0e9db2fa68bec0bd4d8c23a1807b31f6a53aa0e4737a2846f400fff6da038a"},
	} {
		if cacheKey(c[0], c[1], c[2]) != c[3] {
			t.Error(c)
		}
		if locale, _ := ParseLocale(c[0]); locale.Voice() != c[1] {
			t.Error(c[0])
		}
	}
	reference := func(name string) string {
		data, err := os.ReadFile(filepath.Join("..", "..", "..", "native", "engineer", "testdata", "go-reference", name))
		check(t, err)
		return strings.ReplaceAll(string(data), "\r\n", "\n")
	}
	catalog, config := reference("presentation.go.txt"), reference("config.go.txt")
	goNames := map[Intent]string{PitEntry: "IntentPitEntry", PitExit: "IntentPitExit", LapCompleted: "IntentLapCompleted",
		FuelOne: "IntentFuelOneLitre", FuelTwo: "IntentFuelTwoLitres", FuelHalf: "IntentFuelHalfTank",
		CarLeft: "IntentSpotterCarLeft", CarRight: "IntentSpotterCarRight", ThreeWide: "IntentSpotterThreeWide"}
	for locale, section := range []string{"LocaleSpanish", "LocaleEnglish", "LocaleItalian", "LocalePortugueseBrazil"} {
		_, phrases, ok := strings.Cut(catalog, section+": {")
		phrases, _, ended := strings.Cut(phrases, "\n\t\t},")
		if !ok || !ended {
			t.Fatal("catálogo Go", section)
		}
		l := Locale(locale)
		for intent, name := range goNames {
			if !strings.Contains(phrases, `messagepolicy.`+name+`: same("`+intent.Text(l)+`")`) {
				t.Error(l.Code(), intent.Key(), "difiere de Go")
			}
		}
		if !strings.Contains(config, "case \""+l.Code()+"\":\n\t\tvoice = \""+l.Voice()+"\"") {
			t.Error(l.Code(), "voz")
		}
	}
}

func TestClipResolutionIsExactAndReadOnly(t *testing.T) {
	root := t.TempDir()
	names := clipNames(LocaleEs, FuelOne)
	wavPath, mp3Path, legacy := filepath.Join(root, names[0]), filepath.Join(root, names[1]), filepath.Join(root, names[2])
	if kind(t, root, LocaleEs) != "NotFound" || kind(t, filepath.Join(root, "sin-carpeta"), LocaleEs) != "NotFound" {
		t.Fatal("ausente")
	}
	check(t, os.Mkdir(filepath.Join(root, "es"), 0o700))
	check(t, os.WriteFile(legacy, wav(1), 0o600))
	if path, _, duration, err := resolveClip(root, LocaleEs, FuelOne, noMP3); err != nil || path != legacy || duration != time.Second {
		t.Fatal(path, duration, err)
	}
	check(t, os.WriteFile(wavPath, wavBytes(320), 0o600))
	if path, _, duration, err := resolveClip(root, LocaleEs, FuelOne, noMP3); err != nil || path != wavPath || duration != 10*time.Millisecond {
		t.Fatal(path, duration, err)
	}
	if kind(t, root, LocaleEn) != "NotFound" {
		t.Fatal("otro idioma")
	}
	check(t, os.WriteFile(wavPath, []byte("roto"), 0o600))
	check(t, os.WriteFile(mp3Path, []byte("mp3"), 0o600))
	if kind(t, root, LocaleEs) != "InvalidData" {
		t.Fatal("no se prueba otro candidato")
	}
	check(t, os.Remove(wavPath))
	mp3 := func(string) (time.Duration, error) { return time.Second, nil }
	if path, _, _, err := resolveClip(root, LocaleEs, FuelOne, mp3); err != nil || path != mp3Path {
		t.Fatal(path, err)
	}
	check(t, os.Remove(mp3Path))
	check(t, os.Mkdir(wavPath, 0o700))
	if kind(t, root, LocaleEs) != "InvalidInput" {
		t.Fatal("irregular")
	}
}

func TestPCMContract(t *testing.T) {
	if d, err := pcmDuration(wav(8)); err != nil || d != 8*time.Second {
		t.Fatal(d, err)
	}
	if _, err := pcmDuration(wav(9)); err == nil {
		t.Fatal("9 s")
	}
	for _, at := range []int{0, 4, 8, 16, 20, 22, 24, 28, 32, 34, 36, 40} {
		b := wav(1)
		b[at] ^= 0xff
		if _, err := pcmDuration(b); err == nil {
			t.Error("offset", at)
		}
	}
	for n := range 44 {
		if _, err := pcmDuration(wav(1)[:n]); err == nil {
			t.Error("len", n)
		}
	}
}

// Ningún clip válido llega a reproducirse.
func TestVoiceWithoutClips(t *testing.T) {
	silent, err := newVoice("")
	check(t, err)
	if played, err := silent.play(LocaleEs, FuelOne, 100, 30, 0); played || err != nil {
		t.Fatal(played, err)
	}
	root := t.TempDir()
	file := filepath.Join(root, "clip")
	check(t, os.WriteFile(file, nil, 0o600))
	if _, err := NewRadio(LocaleEs, file); err == nil {
		t.Fatal("clips necesita carpeta")
	}
	r := radio(t, LocaleEs, root)
	configure(t, r, func(c *ipc.EngineerSettings2) { c.Volume = 100 })
	s := photo()
	s.State.Player.Fuel.LevelL = domain.Reliable(1.0)
	var out bytes.Buffer
	ingest(t, r, s, Applied{}, 0, &out)
	said := spoken(lines(t, &out))
	if len(said) != 1 || said[0]["voice"] != "missing" || said[0]["text"] != "Queda un litro" || strings.Contains(r.VoiceError(), root) {
		t.Fatal(said, r.VoiceError())
	}
}

func modifiedAt(t *testing.T, path string, stamp time.Time) {
	t.Helper()
	check(t, os.Chtimes(path, stamp, stamp))
}

func settingsJSON(t *testing.T, s any) []byte {
	t.Helper()
	data, err := json.Marshal(s)
	check(t, err)
	return data
}

func TestSettingsPollKeepsLastValid(t *testing.T) {
	path := filepath.Join(t.TempDir(), "engineer.json")
	d := settingsDocument{path: path, settings: DefaultSettings()}
	now := time.Now()
	check(t, d.poll(now))
	factory := ipc.DefaultEngineerSettings()
	factory.Voice = true
	changed := factory
	changed.Locale = "en"
	check(t, os.WriteFile(path, settingsJSON(t, factory), 0o600))
	check(t, d.poll(now))
	stamp := modified(path)
	write := func(data []byte) {
		check(t, os.WriteFile(path, data, 0o600))
		modifiedAt(t, path, stamp)
	}
	write(settingsJSON(t, changed))
	check(t, d.poll(now.Add(999*ms)))
	if d.settings.Locale != "es" {
		t.Fatal("releyó antes de 1 s sin cambio de mtime")
	}
	check(t, d.poll(now.Add(time.Second)))
	if d.settings != changed.V2() {
		t.Fatal("no detectó el cambio")
	}
	write([]byte("{"))
	if d.poll(now.Add(2*time.Second)) == nil || d.settings != changed.V2() {
		t.Fatal("JSON roto")
	}
	write(settingsJSON(t, factory))
	if d.poll(now.Add(2500*ms)) == nil {
		t.Fatal("el error sigue visible hasta el siguiente intento")
	}
	check(t, d.poll(now.Add(3*time.Second)))
	if d.settings != DefaultSettings() {
		t.Fatal(d.settings)
	}
	for i, bad := range []string{"{}", "null", `{"version":1,"enabled":true,"locale":"xx","voice":false,"families":{"fuel":true,"flags":true,"pitstops":true,"laps":true}}`,
		strings.Replace(string(settingsJSON(t, changed)), `{"version"`, `{"volume":1,"version"`, 1), strings.Repeat(" ", controlLimit+1)} {
		check(t, os.WriteFile(path, []byte(bad), 0o600))
		if d.poll(now.Add(time.Duration(10+i)*time.Second)) == nil || d.settings != DefaultSettings() {
			t.Error("aceptado", i)
		}
	}
	check(t, os.Remove(path))
	if d.poll(now.Add(time.Minute)) == nil {
		t.Fatal("desaparecido")
	}
}

func TestStatusReportWritesOnlyOnChange(t *testing.T) {
	root := t.TempDir()
	clips := filepath.Join(root, "clips")
	check(t, os.Mkdir(clips, 0o700))
	r := radio(t, LocaleEs, clips)
	seed := switchedOn()
	seed.Volume = 100
	local := NewLocal(filepath.Join(root, "engineer.json"), seed, clips)
	var out bytes.Buffer
	check(t, local.Poll(r, &out))
	now := time.Now()
	local.publishAt(r, true, "", now, 1000)
	old := time.Unix(0, 0)
	modifiedAt(t, local.path, old)
	local.publishAt(r, true, "", now.Add(999*ms), 1999)
	if !modified(local.path).Equal(old) {
		t.Fatal("reescrito sin cambios")
	}
	local.publishAt(r, true, "", now.Add(time.Second), 2000)
	read := func() map[string]any {
		data, err := os.ReadFile(local.path)
		check(t, err)
		var v map[string]any
		check(t, json.Unmarshal(data, &v))
		return v
	}
	v := read()
	runtime := v["runtime"].(map[string]any)
	voice := runtime["voice"].(map[string]any)
	if v["version"] != 2.0 || runtime["heartbeat_ms"] != 2000.0 || voice["synthesis"] != "unavailable" || voice["voice_input"] != "unavailable" ||
		v["last_message"] != nil || v["error"] != nil || runtime["epoch"] != nil {
		t.Fatal(v)
	}
	// El informe lo lee el lector estricto de ipc que usa el Hub.
	var status ipc.EngineerRuntimeStatus
	delete(voice, "synthesis")
	delete(voice, "voice_input")
	data, err := json.Marshal(runtime)
	check(t, err)
	check(t, json.Unmarshal(data, &status))

	for _, intent := range Intents {
		check(t, os.WriteFile(filepath.Join(clips, clipNames(LocaleEs, intent)[0]), wavBytes(320), 0o600))
	}
	local.scanAt = time.Time{}
	check(t, local.Poll(r, &out))
	if !local.status.Assets["es"] || local.status.Assets["en"] {
		t.Fatal(local.status.Assets)
	}
	check(t, os.WriteFile(filepath.Join(clips, clipNames(LocaleEs, FuelOne)[0]), []byte("roto"), 0o600))
	local.scanAt = time.Time{}
	check(t, local.Poll(r, &out))
	if local.status.Assets["es"] {
		t.Fatal("pack corrupto")
	}
	local.publishAt(r, false, "cierre de prueba", now.Add(time.Second), 2000)
	v = read()
	if v["active"] != false || v["error"] != "cierre de prueba" || v["runtime"].(map[string]any)["connection"] != "disconnected" {
		t.Fatal(v)
	}
}

func observe(journal *flows.Journal, previous *domain.Snapshot, pits bool) *domain.Snapshot {
	next := *previous
	next.Sequence++
	next.State.Cars = []domain.Car{{ID: 7, InPits: domain.Reliable(pits)}}
	journal.Observe(previous, &next)
	return &next
}

func frame(t *testing.T, s *domain.Snapshot, j *flows.Journal, c *flows.Consumer) *flows.Frame {
	t.Helper()
	f := &flows.Frame{Snapshot: s, Tail: j.Tail()}
	if c != nil {
		delivery, err := c.Poll(j)
		check(t, err)
		f.Delivery = delivery
	}
	return f
}

func TestCheckpointRestartDeduplicatesAndNeverRetreats(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cursor.json")
	orphan := path + ".123.checkpoint.tmp"
	check(t, os.WriteFile(orphan, []byte("huérfano"), 0o600))
	journal := flows.NewJournal(flows.Cursor{Epoch: 1})
	snapshot := photo()
	snapshot.Sequence = 1
	apply := func(e *Engineer, f *flows.Frame) Applied {
		t.Helper()
		applied, err := e.Apply(f, path)
		check(t, err)
		return applied
	}
	worker, err := Resume(path)
	check(t, err)
	if worker.Cursor() != nil {
		t.Fatal("sin punto de control")
	}
	if !apply(worker, frame(t, snapshot, journal, nil)).Baseline {
		t.Fatal("base")
	}
	consumer := flows.NewConsumer(*worker.Cursor())
	snapshot = observe(journal, snapshot, true)
	snapshot = observe(journal, snapshot, false)
	first := frame(t, snapshot, journal, consumer)
	if apply(worker, first).Event == nil {
		t.Fatal("evento")
	}
	ack := *worker.Cursor()
	if apply(worker, first).Event != nil || *worker.Cursor() != ack {
		t.Fatal("reentrega con doble avance")
	}
	worker, err = Resume(path)
	check(t, err)
	if *worker.Cursor() != ack {
		t.Fatal("punto de control", *worker.Cursor())
	}
	second := frame(t, snapshot, journal, flows.NewConsumer(ack))
	if applied := apply(worker, second); applied.Event == nil || applied.Event.Cursor.Index != 2 || *worker.Cursor() != journal.Tail() {
		t.Fatal("segundo")
	}
	apply(worker, first)
	if *worker.Cursor() != journal.Tail() {
		t.Fatal("retrocedió")
	}
	older := *snapshot
	older.Sequence--
	if _, err := worker.Apply(frame(t, &older, journal, nil), path); err == nil {
		t.Fatal("foto que retrocede")
	}
	if data, err := os.ReadFile(orphan); err != nil || string(data) != "huérfano" {
		t.Fatal("temporal ajeno", err)
	}
}

func TestGapsAndFailedCheckpoint(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "cursor.json")
	journal := flows.NewJournal(flows.Cursor{Epoch: 1})
	worker := &Engineer{}
	baseline := frame(t, photo(), journal, nil)
	if _, err := worker.Apply(baseline, root); err == nil || worker.Cursor() != nil {
		t.Fatal("un punto de control fallido no avanza")
	}
	if _, err := worker.Apply(baseline, path); err != nil {
		t.Fatal(err)
	}
	restarted := flows.NewJournal(flows.Cursor{Epoch: 2})
	next := photo()
	next.Epoch = 2
	applied, err := worker.Apply(frame(t, next, restarted, flows.NewConsumer(*worker.Cursor())), path)
	check(t, err)
	if applied.Gap == nil || *applied.Gap != flows.GapCoreRestart || !applied.Baseline || applied.Event != nil {
		t.Fatal(applied)
	}
	for _, corrupt := range []string{"corrupto", "[1]", "[1,null]", "[1,2,3]", "[1.0,2]", "null", "[1,18446744073709551615]", strings.Repeat(" ", 129)} {
		check(t, os.WriteFile(path, []byte(corrupt), 0o600))
		if _, err := LoadCursor(path); err == nil {
			t.Error("dado por bueno", corrupt)
		}
		// Dañado cuenta como ninguno: base nueva, sin avisos viejos, y se rehace.
		resumed, err := Resume(path)
		if err != nil || resumed.Cursor() != nil {
			t.Fatal("no vuelve a arrancar", corrupt, err)
		}
		applied, err := resumed.Apply(frame(t, next, restarted, nil), path)
		check(t, err)
		if saved, err := LoadCursor(path); !applied.Baseline || applied.Event != nil || applied.Fact != nil || err != nil || *saved != restarted.Tail() {
			t.Fatal(corrupt, applied, saved, err)
		}
	}
	if _, err := Resume(root); err == nil {
		t.Error("un fallo del disco no es un archivo dañado")
	}
}

// Un disco parado no retiene a quien publica ni el cierre.
func TestAStuckDiskDoesNotHoldTheEngineer(t *testing.T) {
	radio, err := NewRadio(LocaleEs, "")
	if err != nil {
		t.Fatal(err)
	}
	l := NewLocal(filepath.Join(t.TempDir(), "engineer.json"), DefaultSettings(), "")
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	l.save = func([]byte) error { <-release; return nil }
	done := make(chan struct{})
	go func() {
		defer close(done)
		stop := l.Background()
		l.Publish(radio, true, "")
		l.Publish(radio, false, "")
		stop()
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("el cierre espera al disco")
	}
}
