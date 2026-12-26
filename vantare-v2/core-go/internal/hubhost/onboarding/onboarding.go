// Package onboarding: proyección del primer arranque. El hardware del equipo
// nunca se envía a los servicios.
package onboarding

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"unicode"
	"unicode/utf16"

	"vantare/core/internal/hubhost/module"
)

const (
	PricesURL      = "https://vantare.app/#precios"
	KitLimit       = 10
	CPULimit       = 128
	GPUUTF16Limit  = 128 // DXGI_ADAPTER_DESC1.Description
	softwareFlag   = 2
	economyRAMByte = 8 << 30
)

// PerformanceLevel: maximum, high, balanced, economy o minimum.
type PerformanceLevel string

const (
	Economy  PerformanceLevel = "economy"
	Balanced PerformanceLevel = "balanced"
)

// errKind no es un *module.Error: una petición con un valor de más cierra la sesión.
var errKind = errors.New("onboarding: valor desconocido")

func (l *PerformanceLevel) UnmarshalJSON(data []byte) error {
	var s string
	if err := json.Unmarshal(data, &s); err != nil {
		return err
	}
	switch s {
	case "maximum", "high", "balanced", "economy", "minimum":
		*l = PerformanceLevel(s)
		return nil
	}
	return errKind
}

// WidgetKind es uno de los widgets que puede llevar el diseño inicial.
type WidgetKind string

// Widgets en el orden del catálogo, con la posición inicial de cada uno.
// KitWidget es un widget del kit y dónde lo coloca el primer arranque.
type KitWidget struct {
	Kind     WidgetKind `json:"kind"`
	Label    string     `json:"label"`
	Free     bool       `json:"free"`
	Position [2]uint16  `json:"position"`
}

// Widgets es la tabla del kit.
var Widgets = [KitLimit]KitWidget{
	{"standings", "Standings", true, [2]uint16{60, 70}},
	{"relative", "Relative", true, [2]uint16{690, 770}},
	{"delta", "Delta", true, [2]uint16{730, 70}},
	{"pedals", "Pedals", true, [2]uint16{1580, 760}},
	{"racing-flags", "Banderas", false, [2]uint16{580, 70}},
	{"head-to-head", "Duelo", false, [2]uint16{730, 480}},
	{"fuel-strategy", "Combustible", false, [2]uint16{60, 550}},
	{"track-weather", "Clima", false, [2]uint16{60, 850}},
	{"broadcast-tower", "Torre de TV", false, [2]uint16{1500, 70}},
	{"track-map", "Mapa", false, [2]uint16{1350, 550}},
}

func known(k WidgetKind) bool {
	for _, w := range Widgets {
		if w.Kind == k {
			return true
		}
	}
	return false
}

func (k *WidgetKind) UnmarshalJSON(data []byte) error {
	var s string
	if err := json.Unmarshal(data, &s); err != nil {
		return err
	}
	if !known(WidgetKind(s)) {
		return errKind
	}
	*k = WidgetKind(s)
	return nil
}

// ValidKit: no vacío, sin repetidos y dentro del límite.
func ValidKit(kit []WidgetKind) bool {
	if len(kit) == 0 || len(kit) > KitLimit {
		return false
	}
	for i, k := range kit {
		if slices.Contains(kit[:i], k) {
			return false
		}
	}
	return true
}

// Equipment solo lleva nombres y recuentos.
type Equipment struct {
	CPU   *string `json:"cpu"`
	GPU   *string `json:"gpu"`
	Cores *uint32 `json:"cores"`
	RAMGb *uint32 `json:"ramGb"`

	ramBytes uint64
}

// RecommendedLevel no inventa valores que falten.
func (e Equipment) RecommendedLevel() PerformanceLevel {
	lowRAM := e.RAMGb != nil && *e.RAMGb < 8
	if e.ramBytes > 0 {
		lowRAM = e.ramBytes < economyRAMByte
	}
	if (e.Cores != nil && *e.Cores <= 4) || lowRAM {
		return Economy
	}
	return Balanced
}

func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
}

func cpuLabel(name string) *string {
	r := []rune(printable(name))
	if len(r) > CPULimit {
		r = r[:CPULimit]
	}
	out := string(r)
	if strings.TrimSpace(out) == "" {
		return nil
	}
	return &out
}

// gpuLabel excluye adaptadores por software y nombres que no sean UTF-16.
func gpuLabel(flags uint32, name []uint16) *string {
	if flags&softwareFlag != 0 {
		return nil
	}
	if i := slices.Index(name, 0); i >= 0 {
		name = name[:i]
	}
	for i := 0; i < len(name); i++ {
		if utf16.IsSurrogate(rune(name[i])) {
			if i+1 >= len(name) || utf16.DecodeRune(rune(name[i]), rune(name[i+1])) == unicode.ReplacementChar {
				return nil
			}
			i++
		}
	}
	out := strings.TrimSpace(printable(string(utf16.Decode(name))))
	if out == "" {
		return nil
	}
	return &out
}

// View es lo que ve la interfaz.
type View struct {
	Pending          bool             `json:"pending"`
	Simulators       [2]bool          `json:"simulators"`
	Scanning         bool             `json:"scanning"`
	Equipment        Equipment        `json:"equipment"`
	RecommendedLevel PerformanceLevel `json:"recommendedLevel"`
	LayoutReady      bool             `json:"layoutReady"`
	LayoutRevision   *string          `json:"layoutRevision"`
	SettingsRevision string           `json:"settingsRevision"`
	PrivateSession   bool             `json:"privateSession"`
}

// Consent es la parte de la vista de privacidad que decide si se puede acabar.
type Consent struct {
	CrashesDecided, UsageDecided, Protected, CleanupPending, CleanupBusy bool
}

// Ready: los dos consentimientos confirmados y sin limpieza pendiente.
func (c Consent) Ready() bool {
	return c.CrashesDecided && c.UsageDecided && !c.Protected && !c.CleanupPending && !c.CleanupBusy
}

// PrivateExit es la salida de solo esta sesión; la concede un consentimiento que
// no se pudo guardar, nunca el renderer.
type PrivateExit struct{ failed, active bool }

// Record anota el resultado de la última escritura de privacidad: solo conceden
// la salida los errores io, protected y busy.
func (p *PrivateExit) Record(err error) {
	e, ok := err.(*module.Error)
	p.failed = ok && (e.Kind == "io" || e.Kind == "protected" || e.Kind == "busy")
}

func (p *PrivateExit) refresh(c Consent, active bool) {
	p.active = active
	if c.Ready() {
		p.failed = false
	}
}

func (p *PrivateExit) canSkip(pending bool) bool { return pending && p.failed }

func (p *PrivateExit) skip(pending bool) bool {
	if !p.canSkip(pending) {
		return false
	}
	p.failed, p.active = false, true
	return true
}

func (p *PrivateExit) canFinish(c Consent) bool { return !p.failed && !p.active && c.Ready() }

// Finish es lo que se pide guardar; las revisiones son huellas, nunca rutas.
type Finish struct {
	Kit            []WidgetKind     `json:"kit"`
	Level          PerformanceLevel `json:"level"`
	Show           bool             `json:"show"`
	BaseRevision   string           `json:"baseRevision"`
	LayoutRevision *string          `json:"layoutRevision" strict:"required"`
}

// Settings es lo que se necesita del módulo de ajustes.
type Settings interface {
	// Onboarding relee los ajustes: primer arranque hecho y revisión.
	Onboarding() (completed bool, revision string)
	// Layout es el estado del diseño inicial.
	Layout() (ready bool, revision *string)
	// Finish guarda la elección. conflict pide responder con la vista nueva;
	// err es un *module.Error.
	Finish(choice Finish) (conflict bool, err error)
}

// Privacy es lo que se necesita del módulo de privacidad.
type Privacy interface {
	Consent() Consent
	PrivateActive() bool
	EnterPrivate() error
}

// Simulators es lo que se necesita del lanzador.
type Simulators interface {
	Simulators() (installed [2]bool, scanning bool)
}

// Module atiende onboarding.*.
type Module struct {
	Settings  Settings
	Privacy   Privacy
	Launcher  Simulators
	Detect    func() Equipment // nil = no se mira el equipo
	Exit      PrivateExit      // el módulo de privacidad anota aquí sus fallos
	equipment Equipment
	detected  bool
}

func (m *Module) view() View {
	completed, revision := m.Settings.Onboarding()
	installed, scanning := m.Launcher.Simulators()
	pending := !completed && !m.Exit.active
	if pending && !m.detected {
		if m.Detect != nil {
			m.equipment = m.Detect()
		}
		m.detected = true
	}
	ready, layout := m.Settings.Layout()
	return View{
		Pending: pending, Simulators: installed, Scanning: scanning,
		Equipment: m.equipment, RecommendedLevel: m.equipment.RecommendedLevel(),
		LayoutReady: ready, LayoutRevision: layout, SettingsRevision: revision,
		PrivateSession: m.Exit.active,
	}
}

type accepted struct {
	Accepted bool `json:"accepted"`
}

type conflict struct {
	Current View `json:"current"`
}

func (*Module) Methods() []string { return orders.Methods() }
func (*Module) Topics() []string  { return nil }

// Request pone al día la salida privada antes de atender.
func (m *Module) Request(h module.Host, id uint32, method string, params json.RawMessage) (any, error) {
	run, err := orders.Read(method, params)
	if err != nil {
		return nil, err
	}
	m.Exit.refresh(m.Privacy.Consent(), m.Privacy.PrivateActive())
	return run(m, module.Call{Host: h, ID: id, Method: method})
}

// failed anota el fallo en Diagnóstico y responde con él.
func failed(c module.Call, section string, err error) (any, error) {
	if e, ok := err.(*module.Error); ok {
		c.Observed().Note(section, e)
	}
	return nil, err
}

var orders = module.Orders[*Module]{
	"onboarding.get": module.Plain(func(m *Module, _ module.Call) (any, error) { return module.Reply(m.view(), nil) }),
	"onboarding.finish": module.On(func(m *Module, c module.Call, p *Finish) (any, error) {
		if !m.Exit.canFinish(m.Privacy.Consent()) {
			return failed(c, "privacy", module.ErrDenied)
		}
		stale, err := m.Settings.Finish(*p)
		if stale {
			err = &module.Error{Kind: "onboardingConflict", Data: conflict{m.view()}}
		}
		if err != nil {
			return failed(c, "settings", err)
		}
		return module.Reply(m.view(), nil)
	}),
	"onboarding.skipPrivate": module.Plain(func(m *Module, c module.Call) (any, error) {
		completed, _ := m.Settings.Onboarding()
		if !m.Exit.canSkip(!completed) {
			return failed(c, "settings", module.ErrDenied)
		}
		if err := m.Privacy.EnterPrivate(); err != nil {
			return failed(c, "settings", err)
		}
		m.Exit.skip(!completed)
		return accepted{true}, nil
	}),
	// La dirección fija la abre el proceso principal.
	"onboarding.prices": module.Plain(func(_ *Module, c module.Call) (any, error) {
		return failed(c, "settings", module.ErrUnsupported)
	}),
}
