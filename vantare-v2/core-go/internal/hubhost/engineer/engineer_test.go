package engineer

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	core "vantare/core/internal/engineer"
	"vantare/core/internal/hubhost/corpustest"
	"vantare/core/internal/hubhost/filestest"
	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/ipc"
	"vantare/core/internal/launcher"
)

func TestCorpus(t *testing.T) {
	for _, m := range corpustest.Messages(t, "engineer") {
		var target any
		switch {
		case m.Where == "request" && m.Name == "engineer.save":
			target = &struct {
				Settings     Prefs  `json:"settings"`
				BaseRevision string `json:"baseRevision"`
			}{}
		case m.Where == "request" && m.Name == "engineer.preview":
			target = &struct {
				Intent string `json:"intent"`
			}{}
		case m.Where == "request" && m.Name == "engineer.history.get":
			target = &struct {
				ID string `json:"id"`
			}{}
		case m.Where == "request":
			target = &struct{}{}
		case m.Name == "engineer.save":
			target = &saveReply{}
		case m.Name == "engineer.preview":
			target = &previewReply{}
		case m.Name == "engineer.history.list":
			target = &struct {
				Races []Race `json:"races"`
			}{}
		case m.Name == "engineer.history.get":
			target = &module.Value[Detail]{}
		case m.Where == "failure":
			target = &conflict{}
		default:
			target = &module.Value[View]{}
		}
		corpustest.Roundtrip(t, m.Where+" "+m.Name, m.Body, target)
	}
}

type host struct {
	module.Host
	now        time.Time
	subscribed bool
	denied     bool
	events     []View
	replies    []string
}

func (h *host) Now() time.Time { return h.now }
func (h *host) Status() module.CoreStatus {
	return module.CoreStatus{Access: module.AccessView{Verified: true, Engineer: !h.denied}}
}
func (h *host) Subscribed(string) bool { return h.subscribed }
func (h *host) Emit(_ string, payload any) error {
	h.events = append(h.events, payload.(module.Value[View]).Value)
	return nil
}
func (h *host) Reply(_ uint32, _ string, payload any, err error) error {
	h.replies = append(h.replies, payload.(previewReply).Result)
	return err
}

type fixture struct {
	t      *testing.T
	dir    string
	m      *Module
	h      *host
	probed []launcher.Hotkey
	taken  error
}

func setup(t *testing.T) *fixture {
	dir := t.TempDir()
	f := &fixture{t: t, dir: dir, h: &host{now: time.Now()},
		m: New(&filestest.Files{}, filepath.Join(dir, "engineer.json"), filepath.Join(dir, "launcher.json"))}
	f.m.packs = core.NewPacks(filepath.Join(dir, "voces"))
	f.m.probe = func(k launcher.Hotkey) error { f.probed = append(f.probed, k); return f.taken }
	return f
}

func (f *fixture) write(name, content string) {
	f.t.Helper()
	if err := os.WriteFile(filepath.Join(f.dir, name), []byte(content), 0o600); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) read(name string) string {
	data, err := os.ReadFile(filepath.Join(f.dir, name))
	if errors.Is(err, os.ErrNotExist) {
		return ""
	}
	if err != nil {
		f.t.Fatal(err)
	}
	return string(data)
}

func (f *fixture) call(method, params string) (any, error) {
	return f.m.Request(f.h, 7, method, []byte(params))
}

func (f *fixture) get() View {
	f.t.Helper()
	reply, err := f.call("engineer.get", `{"method":"engineer.get"}`)
	if err != nil {
		f.t.Fatal(err)
	}
	return reply.(module.Value[View]).Value
}

func (f *fixture) save(prefs Prefs, base string) (any, error) {
	data, err := json.Marshal(map[string]any{"method": "engineer.save", "settings": prefs, "baseRevision": base})
	if err != nil {
		f.t.Fatal(err)
	}
	return f.call("engineer.save", string(data))
}

// alive publica un estado como el del Ingeniero.
func (f *fixture) alive(extra string) {
	f.write("engineer-status.json", fmt.Sprintf(`{"version":2,"active":true,"assets":{"es":true,"en":true,"it":false,"pt-BR":true},
		"mute":{"muted":true,"key":"","state":"none"},%s"runtime":{"heartbeat_ms":%d}}`, extra, f.h.now.UnixMilli()))
}

const oldV1 = `{"version":1,"enabled":true,"locale":"en","voice":false,"families":{"fuel":true,"flags":false,"pitstops":true,"laps":false}}`

func TestSettingsStartFromTheOldDocumentAndNeverTouchIt(t *testing.T) {
	f := setup(t)
	f.write("engineer.json", oldV1)
	v := f.get()
	if v.Unreadable || v.Settings != (Prefs{Chatter: "normal", Locale: "en", Volume: 0, RadioEffect: 10, Spotter: true, Fuel: true, Pitstops: true}) {
		t.Fatalf("%+v", v)
	}
	if v.Phrases[0] != (Phrase{"spotter", "spotter.car_left", "Car left"}) || len(v.Phrases) != 4 {
		t.Fatal("las frases salen del núcleo, en su idioma", v.Phrases)
	}
	next := v.Settings
	next.Volume, next.Enabled = 40, true
	if _, err := f.save(next, v.Revision); err != nil {
		t.Fatal(err)
	}
	var written ipc.EngineerSettings2
	if err := json.Unmarshal([]byte(f.read("engineer-2.json")), &written); err != nil {
		t.Fatal(err)
	}
	// Lo que la pantalla no enseña (estrategia) se conserva.
	if written.Volume != 40 || !written.Enabled || !written.Strategy || written.Families.Flags || f.read("engineer.json") != oldV1 {
		t.Fatalf("%+v", written)
	}
}

func TestSaveNeedsTheDocumentToStayAsItWasRead(t *testing.T) {
	f := setup(t)
	v := f.get()
	if v.Revision != "" || v.Unreadable {
		t.Fatalf("%+v", v)
	}
	f.write("engineer.json", oldV1) // aparece entre leer y guardar
	_, err := f.save(v.Settings, v.Revision)
	var failure *module.Error
	if !errors.As(err, &failure) || failure.Kind != "engineerConflict" || failure.Data.(conflict).Current.Settings.Locale != "en" ||
		f.read("engineer-2.json") != "" {
		t.Fatal(err)
	}
	// Y con el v2 ya escrito, otro cambio por fuera también se nota.
	v = f.get()
	if _, err := f.save(v.Settings, v.Revision); err != nil {
		t.Fatal(err)
	}
	v = f.get()
	f.write("engineer-2.json", strings.Replace(f.read("engineer-2.json"), `"volume": 0`, `"volume": 9`, 1))
	if _, err := f.save(v.Settings, v.Revision); !errors.As(err, &failure) || failure.Kind != "engineerConflict" || f.get().Settings.Volume != 9 {
		t.Fatal(err)
	}
}

func TestChatterAndSavedLapsSurviveTheScreen(t *testing.T) {
	f := setup(t)
	f.write("engineer.json", strings.Replace(oldV1, `"laps":false`, `"laps":true`, 1))
	save := func(change func(*Prefs)) string {
		t.Helper()
		v := f.get()
		change(&v.Settings)
		if _, err := f.save(v.Settings, v.Revision); err != nil {
			t.Fatal(err)
		}
		return f.read("engineer-2.json")
	}
	// Sin elegirlo se ve Normal y no se escribe.
	if written := save(func(p *Prefs) { p.Volume = 40 }); strings.Contains(written, "chatter") || !strings.Contains(written, `"laps": true`) {
		t.Fatal(written)
	}
	if written := save(func(p *Prefs) { p.Chatter = "low" }); !strings.Contains(written, `"chatter": "low"`) {
		t.Fatal(written)
	}
	// Elegido antes, volver a Normal sí se escribe.
	if written := save(func(p *Prefs) { p.Chatter = "normal" }); !strings.Contains(written, `"chatter": "normal"`) {
		t.Fatal(written)
	}
	f.write("engineer-2.json", strings.Replace(f.read("engineer-2.json"), `"chatter": "normal"`, `"chatter": "high"`, 1))
	if written := save(func(p *Prefs) { p.Flags = false }); !strings.Contains(written, `"chatter": "high"`) || !strings.Contains(written, `"laps": true`) {
		t.Fatal(written)
	}
}

func TestABrokenDocumentIsCopiedBeforeReplacingIt(t *testing.T) {
	f := setup(t)
	f.write("engineer.json", oldV1)
	f.write("engineer-2.json", "{roto")
	v := f.get()
	if !v.Unreadable || v.Settings.Locale != "es" {
		t.Fatalf("roto, se enseñan los de fábrica, no los antiguos: %+v", v)
	}
	if _, err := f.save(v.Settings, v.Revision); err != nil {
		t.Fatal(err)
	}
	if f.read("engineer-2.rota.json") != "{roto" || f.get().Unreadable {
		t.Fatal(f.read("engineer-2.rota.json"))
	}
}

func TestAChosenKeyIsCheckedAgainstProfilesAndWindows(t *testing.T) {
	f := setup(t)
	document := launcher.DefaultDocument()
	profile := launcher.NewProfile("qa", "Carrera")
	profile.Hotkey = "Ctrl + Alt + M"
	document.Profiles = []launcher.Profile{profile}
	data, err := document.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	f.write("launcher.json", string(data))
	v := f.get()
	rejected := func(key string) *Rejection {
		t.Helper()
		next := v.Settings
		next.MuteKey = key
		reply, err := f.save(next, v.Revision)
		if err != nil {
			t.Fatal(err)
		}
		return reply.(saveReply).Rejected
	}
	if r := rejected("alt+ctrl+m"); r == nil || r.Reason != "profile" || *r.Name != "Carrera" || len(f.probed) != 0 {
		t.Fatal(r)
	}
	if r := rejected("f12"); r == nil || r.Reason != "invalid" {
		t.Fatal(r)
	}
	f.taken = errors.New("ocupada")
	if r := rejected("f8"); r == nil || r.Reason != "windows" || f.read("engineer-2.json") != "" {
		t.Fatal(r)
	}
	f.taken = nil
	if r := rejected("f8"); r != nil || !strings.Contains(f.read("engineer-2.json"), `"mute_key": "f8"`) {
		t.Fatal(r)
	}
	// La misma tecla no se vuelve a probar: el Ingeniero ya la puede tener.
	v, f.taken = f.get(), errors.New("es la nuestra")
	probes := len(f.probed)
	if r := rejected("F8"); r != nil || len(f.probed) != probes {
		t.Fatal(r, f.probed)
	}
}

func TestStateComesOnlyFromALiveEngineer(t *testing.T) {
	f := setup(t)
	f.alive("")
	v := f.get()
	if !v.Running || !v.Muted || v.KeyState != "none" || !slices.Equal(v.MissingVoices, []string{"it"}) {
		t.Fatalf("%+v", v)
	}
	f.h.now = f.h.now.Add(heartbeatLimit)
	if v = f.get(); v.Running || v.Muted || len(v.MissingVoices) != 4 {
		t.Fatalf("un latido viejo no cuenta y sin clips no hay voz: %+v", v)
	}
}

func TestSwitchedOnItStartsAndThenDoesNot(t *testing.T) {
	f := setup(t)
	if v := f.get(); v.Settings.Enabled || v.Starting {
		t.Fatalf("de fábrica, apagado: %+v", v)
	}
	if _, err := f.call("engineer.restart", `{"method":"engineer.restart"}`); !errors.Is(err, module.ErrRejected) {
		t.Fatal("apagado no se rearranca", err)
	}
	v := f.get()
	v.Settings.Enabled, v.Settings.Volume = true, 30
	if _, err := f.save(v.Settings, v.Revision); err != nil {
		t.Fatal(err)
	}
	starting := func(want bool, why string) {
		t.Helper()
		if v := f.get(); v.Starting != want || v.Running {
			t.Fatalf("%s: %+v", why, v)
		}
	}
	starting(true, "recién encendido")
	f.h.now = f.h.now.Add(startWait)
	starting(false, "no arranca")
	reply, err := f.call("engineer.restart", `{"method":"engineer.restart"}`)
	if err != nil {
		t.Fatal(err)
	}
	if v := reply.(module.Value[View]).Value; !v.Starting || v.Settings.Volume != 30 ||
		!strings.Contains(f.read("engineer-2.json"), `"restart": 1`) {
		t.Fatalf("%+v %s", v, f.read("engineer-2.json"))
	}
	// Sin derecho nadie lo arranca: el plazo cuenta desde que vuelve.
	f.h.denied = true
	for _, method := range f.m.Methods() {
		if _, err := f.call(method, `{"method":"`+method+`"}`); !errors.Is(err, module.ErrDenied) {
			t.Error(method, "sin derecho", err)
		}
	}
	f.h.subscribed, f.h.events = true, nil
	tick := func() {
		t.Helper()
		f.h.now = f.h.now.Add(pollEvery)
		if err := f.m.Tick(f.h); err != nil {
			t.Fatal(err)
		}
	}
	if tick(); f.m.Subscribe(f.h, topic) != nil || len(f.h.events) != 0 {
		t.Fatal("sin derecho no se manda nada", f.h.events)
	}
	f.h.now, f.h.denied = f.h.now.Add(startWait), false
	starting(true, "derecho recuperado")
	if tick(); len(f.h.events) != 1 {
		t.Fatal("con el derecho de vuelta se manda el estado", f.h.events)
	}
	f.alive("")
	if v := f.get(); !v.Running || v.Starting {
		t.Fatalf("%+v", v)
	}
}

func TestPreviewGoesThroughTheMailboxAndWaitsForItsAnswer(t *testing.T) {
	f := setup(t)
	preview := func() (any, error) {
		return f.call("engineer.preview", `{"method":"engineer.preview","intent":"flags.yellow"}`)
	}
	if reply, err := preview(); err != nil || reply.(previewReply).Result != "notRunning" || f.read("engineer-request.json") != "" {
		t.Fatal("sin Ingeniero no se deja nada", reply, err)
	}
	f.alive("")
	if _, err := preview(); !errors.Is(err, module.ErrLater) {
		t.Fatal(err)
	}
	var request struct{ ID, Intent string }
	if err := json.Unmarshal([]byte(f.read("engineer-request.json")), &request); err != nil || request.Intent != "flags.yellow" || request.ID == "" {
		t.Fatal(err, request)
	}
	if _, err := preview(); !errors.Is(err, module.ErrBusy) {
		t.Fatal(err)
	}
	// Una contestación a otra petición no vale.
	f.alive(`"request":{"id":"otra","result":"played"},`)
	if err := f.m.Tick(f.h); err != nil || len(f.h.replies) != 0 {
		t.Fatal(err, f.h.replies)
	}
	f.alive(fmt.Sprintf(`"request":{"id":%q,"result":"volume_zero"},`, request.ID))
	if err := f.m.Tick(f.h); err != nil || !slices.Equal(f.h.replies, []string{"volumeZero"}) {
		t.Fatal(err, f.h.replies)
	}
	if _, err := preview(); !errors.Is(err, module.ErrLater) {
		t.Fatal(err)
	}
	f.h.now = f.h.now.Add(answerWait + time.Second)
	if err := f.m.Tick(f.h); err != nil || f.h.replies[1] != "noAnswer" {
		t.Fatal(err, f.h.replies)
	}
}

func TestOnlyChangesAreEmitted(t *testing.T) {
	f := setup(t)
	f.h.subscribed = true
	tick := func() {
		f.h.now = f.h.now.Add(pollEvery)
		if err := f.m.Tick(f.h); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.m.Subscribe(f.h, topic); err != nil {
		t.Fatal(err)
	}
	tick()
	tick()
	f.write("engineer.json", oldV1)
	tick()
	if len(f.h.events) != 2 || f.h.events[1].Settings.Locale != "en" {
		t.Fatal(len(f.h.events))
	}
}

func TestHistoryIsListedAndReadWithoutTheEngineer(t *testing.T) {
	f := setup(t)
	list := func() []Race {
		t.Helper()
		reply, err := f.call("engineer.history.list", `{"method":"engineer.history.list"}`)
		if err != nil {
			t.Fatal(err)
		}
		return reply.(struct {
			Races []Race `json:"races"`
		}).Races
	}
	if races := list(); races == nil || len(races) != 0 {
		t.Fatal(races)
	}
	if err := os.Mkdir(filepath.Join(f.dir, "engineer-history"), 0o700); err != nil {
		t.Fatal(err)
	}
	f.write("engineer-history/1-1.jsonl", `{"kind":"session","track":"Spa","type":"qualifying","at_ms":5}
{"kind":"alert","id":1,"intent":"flags.blue","text":"Bandera azul","audio":"disabled"}
`)
	f.write("engineer-history/2-1.jsonl", `{"kind":"session","track":"Sebring","type":"race","at_ms":9}
{"kind":"alert","id":1,"intent":"spotter.car_left","text":"Coche a la izquierda","audio":"started","clock_s":12.9,"laps":0}
{"kind":"audio","id":1,"audio":"cancelled"}
{"kind":"alert","id":2,"intent":"flags.yellow","text":"Bandera amarilla","audio":"started","clock_s":560}
{"kind":"audio","id":2,"audio":"failed"}
{"kind":"restart","clock_s":700,"at_ms":10}
{"kind":"alert","id":1,"intent":"fuel.low_2l","text":"Quedan dos litros","audio":"disabled","muted":true,"clock_s":710}
{"kind":"alert","id":2,"intent":"laps.completed","text":"Vuelta completada","audio":"missing","clock_s":720}
`)
	f.write("engineer-history/3-1.jsonl", "sin cabecera\n")
	races := list()
	want := Race{ID: "2-1", Track: "Sebring", Kind: "race", StartedMs: 9, Alerts: 4, Voiced: 1, Incomplete: true}
	if len(races) != 2 || races[0] != want || races[1].ID != "1-1" || races[1].Incomplete {
		t.Fatalf("%+v", races)
	}
	reply, err := f.call("engineer.history.get", `{"method":"engineer.history.get","id":"2-1"}`)
	if err != nil {
		t.Fatal(err)
	}
	d := reply.(module.Value[Detail]).Value
	var sounds []string
	for _, a := range d.Alerts {
		sounds = append(sounds, a.Sound)
	}
	if !slices.Equal(sounds, []string{"voice", "text", "muted", "text"}) || *d.Alerts[0].ClockS != 12 || *d.Alerts[0].Lap != 1 ||
		d.Alerts[1].Lap != nil || !slices.Equal(d.Gaps, []Gap{{560, 700}}) {
		t.Fatal(sounds, d.Gaps)
	}
	// Solo se abre lo que está en la lista del historial.
	for _, id := range []string{"9-9", "../engineer", "3-1", ""} {
		data, _ := json.Marshal(map[string]string{"method": "engineer.history.get", "id": id})
		if _, err := f.call("engineer.history.get", string(data)); !errors.Is(err, module.ErrRejected) {
			t.Error(id, err)
		}
	}
}

// El efecto de radio se lee como 10 de un engineer-2.json que no lo tiene o
// que trae el antiguo radio_noise, sin darlo por roto; se guarda lo elegido y
// más de 100 se rechaza.
func TestRadioEffectIsSavedAndBounded(t *testing.T) {
	f := setup(t)
	f.write("engineer-2.json", `{"version":2,"enabled":true,"locale":"en","families":{"fuel":true,"flags":true,"pitstops":true,"laps":true},"spotter":true,"strategy":true,"volume":40,"mute_key":"","restart":0,"radio_noise":30}`)
	v := f.get()
	if v.Unreadable || v.Settings.RadioEffect != 10 || v.Settings.Volume != 40 || !v.Settings.Enabled {
		t.Fatalf("%+v", v)
	}
	next := v.Settings
	next.RadioEffect = 101
	if _, err := f.save(next, v.Revision); !errors.Is(err, module.ErrRejected) {
		t.Fatal(err)
	}
	next.RadioEffect = 0
	if _, err := f.save(next, v.Revision); err != nil {
		t.Fatal(err)
	}
	saved := f.read("engineer-2.json")
	if !strings.Contains(saved, `"radio_effect": 0`) || strings.Contains(saved, "radio_noise") || f.get().Settings.RadioEffect != 0 {
		t.Fatal(saved)
	}
}
