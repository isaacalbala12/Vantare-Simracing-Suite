//go:build windows

package main

// Revisión 3 de #3049: pruebas que HOY FALLAN y demuestran trabajo perdido. Cada
// una exige lo que la persona espera; no describen el comportamiento actual.

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"vantare/core/internal/hubhost"
	"vantare/core/internal/hubhost/module"
)

// movableCore es el núcleo de mentira con la generación de cuenta cambiable.
type movableCore struct {
	signedIn
	generation *string
	person     string
	live       bool
}

func (c *movableCore) Status(now time.Time) module.CoreStatus {
	status := c.signedIn.Status(now)
	status.AccountGeneration, status.Person, status.Live = c.generation, c.person, c.live
	if c.generation == nil {
		status.Rights, status.Access = module.Unavailable, module.AccessView{}
	}
	return status
}

type desk struct {
	t       *testing.T
	session *hubhost.Session
	core    *movableCore
	out     *bytes.Buffer
}

func newDesk(t *testing.T) *desk {
	t.Helper()
	dir := t.TempDir()
	for _, name := range []string{"VANTARE_NATIVE_DATA_ROOT", "LOCALAPPDATA", "APPDATA"} {
		t.Setenv(name, dir)
	}
	env := module.Env{DataDir: dir, Layout: filepath.Join(dir, "layout.json"), Launcher: filepath.Join(dir, "launcher.json"),
		Engineer: filepath.Join(dir, "engineer.json"), Recordings: filepath.Join(dir, "recordings")}
	a, err := assemble(hubhost.Args{Pipe: "vantare-test-" + filepath.Base(dir), Env: env}, dir, "development", nil)
	if err != nil {
		t.Fatal(err)
	}
	generation := qaAccount
	core := &movableCore{generation: &generation, person: "persona-a"}
	out := &bytes.Buffer{}
	session, err := hubhost.NewSession(hubhost.Options{Core: core, Out: out, Modules: a.Modules})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { session.Close(); a.Core.Close() })
	d := &desk{t, session, core, out}
	d.send(`{"kind":"hello","version":74}`)
	return d
}

func (d *desk) tick() {
	d.t.Helper()
	if _, err := d.session.Tick(time.Now(), func() bool { return false }); err != nil {
		d.t.Fatal("tick:", err)
	}
}

func (d *desk) send(message string) string {
	d.t.Helper()
	d.tick()
	d.out.Reset()
	if _, err := d.session.Receive([]byte(message)); err != nil {
		d.t.Fatalf("la sesión del Hub se cierra: %v", err)
	}
	d.tick()
	var reply strings.Builder
	for raw := d.out.Bytes(); len(raw) >= 4; {
		n := binary.LittleEndian.Uint32(raw)
		reply.Write(raw[4 : 4+n])
		raw = raw[4+n:]
	}
	return reply.String()
}

func createMessage(id int, revision, name string) string {
	return fmt.Sprintf(`{"kind":"request","id":%d,"request":{"method":"strategy.create","revision":%q,"basePaceSeconds":"90.472",`+
		`"fuelPerLapLiters":"1.83","inputs":null,"fields":{"class":"GT3","driverInitials":"PI","driverName":"Pilot",`+
		`"durationMinutes":"90","fuelCapacityLiters":"82","name":"%s","pitTransitSeconds":"25","startAt":"","team":"",`+
		`"track":"Fuji","variantMode":"dry","variantName":"Base","variantNote":""}}}`, id, revision, name)
}

// draft deja una estrategia creada y sin guardar.
func (d *desk) draft() {
	d.t.Helper()
	var opened struct {
		Result struct {
			Value struct {
				Revision string `json:"revision"`
			} `json:"value"`
		} `json:"result"`
	}
	raw := d.send(`{"kind":"request","id":1,"request":{"method":"strategy.open"}}`)
	if err := json.Unmarshal([]byte(raw), &opened); err != nil {
		d.t.Fatal(raw, err)
	}
	if got := d.send(createMessage(2, opened.Result.Value.Revision, "Mi carrera")); !strings.Contains(got, `"dirty":true`) {
		d.t.Fatal("no se crea el borrador:", got)
	}
}

func (d *desk) mustKeepDraft(when string) {
	d.t.Helper()
	got := d.send(`{"kind":"request","id":90,"request":{"method":"strategy.view"}}`)
	if !strings.Contains(got, "Mi carrera") || !strings.Contains(got, `"dirty":true`) {
		d.t.Errorf("%s: la estrategia sin guardar se ha perdido: %s", when, got)
	}
}

// Otra pantalla (perfil, informe, perfil del Lanzador sin guardar) veta el
// cierre: el Hub sigue abierto y nada de lo que había debe perderse.
func TestRevision3VetoedCloseKeepsTheStrategyDraft(t *testing.T) {
	d := newDesk(t)
	d.draft()
	if got := d.send(`{"kind":"request","id":3,"request":{"method":"window.close"}}`); !strings.Contains(got, "closeRequested") {
		t.Fatal(got)
	}
	d.send(`{"kind":"closeAnswer","allow":false}`)
	d.mustKeepDraft("cierre cancelado")
}

// El supervisor relanza el núcleo si cae y el Hub sigue. La generación es
// aleatoria por arranque (rights.OpenOwner): la misma persona parece otra.
func TestRevision3CoreRestartKeepsTheStrategyDraft(t *testing.T) {
	d := newDesk(t)
	d.draft()
	d.core.generation = nil // el núcleo no está
	d.tick()
	again := strings.Repeat("b", 64) // la misma cuenta, otro arranque
	d.core.generation = &again
	d.tick()
	d.mustKeepDraft("núcleo relanzado con la misma cuenta")
}

// Lo que otra persona no puede ver es el borrador: ni tras relanzar el núcleo ni
// entrando en la misma sesión del Hub, y tampoco vuelve a quien lo dejó.
func TestRevision3AnotherPersonNeverSeesTheStrategyDraft(t *testing.T) {
	d := newDesk(t)
	d.draft()
	d.core.generation = nil // no se sabe quién es: ni se enseña ni se borra
	if got := d.send(`{"kind":"request","id":90,"request":{"method":"strategy.view"}}`); strings.Contains(got, "Mi carrera") {
		t.Error("se enseña sin saber quién es:", got)
	}
	other := strings.Repeat("c", 64)
	d.core.generation, d.core.person = &other, "persona-b"
	for _, method := range []string{"strategy.view", "strategy.open", "strategy.view"} {
		if got := d.send(`{"kind":"request","id":91,"request":{"method":"` + method + `"}}`); strings.Contains(got, "Mi carrera") {
			t.Error("otra persona ve el borrador:", method, got)
		}
	}
}

// Medio emoji es una cadena válida en JavaScript y JSON.stringify la escribe
// \ud83d. Debe rechazarse esa petición, no cerrar el Hub con lo demás sin guardar.
func TestRevision3HalfAnEmojiDoesNotCloseTheHub(t *testing.T) {
	d := newDesk(t)
	d.draft()
	d.send(createMessage(4, strings.Repeat("a", 64), `Carrera \ud83d`))
	d.mustKeepDraft("texto con medio emoji")
}
