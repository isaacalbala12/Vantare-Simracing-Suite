package engineer

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"time"

	core "vantare/core/internal/engineer"
	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/ipc"
)

// Prefs es lo que se cambia desde la pantalla. Lo que el documento guarda y
// ella no enseña (estrategia, rearranques) se conserva al escribir.
type Prefs struct {
	Enabled bool   `json:"enabled"`
	Locale  string `json:"locale"`
	Volume  uint8  `json:"volume"`
	// RadioEffect va de 0 a 100.
	RadioEffect uint8 `json:"radioEffect"`
	// Chatter es "low", "normal" o "high"; la pantalla no recibe el vacío.
	Chatter  string `json:"chatter"`
	MuteKey  string `json:"muteKey"`
	Spotter  bool   `json:"spotter"`
	Flags    bool   `json:"flags"`
	Fuel     bool   `json:"fuel"`
	Pitstops bool   `json:"pitstops"`
	Laps     bool   `json:"laps"`
}

func prefsOf(s ipc.EngineerSettings2) Prefs {
	return Prefs{Chatter: cmp.Or(s.Chatter, "normal"),
		Enabled: s.Enabled, Locale: s.Locale, Volume: s.Volume, RadioEffect: s.RadioEffect,
		MuteKey: s.MuteKey, Spotter: s.Spotter,
		Flags: s.Families.Flags, Fuel: s.Families.Fuel, Pitstops: s.Families.Pitstops, Laps: s.Families.Laps}
}

func (p Prefs) apply(s ipc.EngineerSettings2) ipc.EngineerSettings2 {
	s.Enabled, s.Locale, s.Volume, s.MuteKey, s.Spotter = p.Enabled, p.Locale, p.Volume, p.MuteKey, p.Spotter
	s.RadioEffect = p.RadioEffect
	// «normal» no se escribe en un archivo que no lo tenía: queda como estaba.
	if s.Chatter != "" || p.Chatter != "normal" {
		s.Chatter = p.Chatter
	}
	s.Families = ipc.EngineerFamilies{Fuel: p.Fuel, Flags: p.Flags, Pitstops: p.Pitstops, Laps: p.Laps}
	return s
}

// Phrase es la que toca «Oír» en un tipo de aviso.
type Phrase struct {
	Family string `json:"family"`
	Intent string `json:"intent"`
	Text   string `json:"text"`
}

// View es EngineerView.
type View struct {
	Revision      string   `json:"revision"`
	Unreadable    bool     `json:"unreadable"`
	Settings      Prefs    `json:"settings"`
	Running       bool     `json:"running"`
	Starting      bool     `json:"starting"`
	Muted         bool     `json:"muted"`
	KeyState      string   `json:"keyState"`
	MissingVoices []string `json:"missingVoices"`
	Phrases       []Phrase `json:"phrases"`
}

var samples = [...]core.Intent{core.CarLeft, core.Yellow, core.FuelTwo, core.EngageLimiter}

var keyStates = map[ipc.MuteKeyState]string{
	ipc.MuteKeyNone: "none", ipc.MuteKeyWaiting: "waiting", ipc.MuteKeyRegistered: "registered",
	ipc.MuteKeyInUse: "inUse", ipc.MuteKeyInvalid: "invalid", ipc.MuteKeyFailed: "failed",
}

// status es lo que se lee de engineer-status.json; el resto no se enseña.
type status struct {
	Active  bool                `json:"active"`
	Assets  map[string]bool     `json:"assets"`
	Request *ipc.EngineerAnswer `json:"request"`
	Mute    ipc.EngineerMute    `json:"mute"`
	Runtime struct {
		HeartbeatMs uint64 `json:"heartbeat_ms"`
	} `json:"runtime"`
}

// heartbeatLimit: el Ingeniero late cada segundo; más viejo, no está.
const heartbeatLimit = 10 * time.Second

// readStatus devuelve nil si no hay un Ingeniero vivo: sin archivo, ilegible,
// apagándose o sin latido reciente.
func (m *Module) readStatus(now time.Time) *status {
	data, err := m.files.ReadOptional(m.statusPath, controlLimit)
	var s status
	if err != nil || data == nil || json.Unmarshal(data, &s) != nil || !s.Active {
		return nil
	}
	age := now.Sub(time.UnixMilli(int64(s.Runtime.HeartbeatMs)))
	if age >= heartbeatLimit || age <= -heartbeatLimit {
		return nil
	}
	return &s
}

// document es el archivo de ajustes tal como está.
type document struct {
	settings   ipc.EngineerSettings2
	revision   string
	v2         []byte // bytes de engineer-2.json; nil si no existe
	unreadable bool
}

func digest(kind string, data []byte) string {
	sum := sha256.Sum256(data)
	return kind + ":" + hex.EncodeToString(sum[:])
}

// read lee engineer-2.json y, sin él, el v1 convertido. Sin ninguno, o con el
// que hay roto, los de fábrica.
func (m *Module) read() document {
	d := document{settings: core.DefaultSettings()}
	data, err := m.files.ReadOptional(ipc.EngineerSettings2Path(m.path), controlLimit)
	if err != nil {
		d.unreadable = true
		return d
	}
	if data != nil {
		d.v2, d.revision = data, digest("v2", data)
		var s ipc.EngineerSettings2
		if json.Unmarshal(data, &s) != nil || s.Validate() != nil {
			d.unreadable = true
			return d
		}
		d.settings = s
		return d
	}
	data, err = m.files.ReadOptional(m.path, controlLimit)
	if err != nil {
		d.unreadable = true
		return d
	}
	if data == nil {
		return d
	}
	d.revision = digest("v1", data)
	var v1 ipc.EngineerSettings
	if json.Unmarshal(data, &v1) != nil || v1.Validate() != nil {
		d.unreadable = true
		return d
	}
	d.settings = v1.V2()
	return d
}

func (m *Module) view(h module.Host) View {
	now := h.Now()
	d := m.read()
	v := View{Revision: d.revision, Unreadable: d.unreadable, Settings: prefsOf(d.settings),
		KeyState: "none", MissingVoices: []string{}, Phrases: []Phrase{}}
	locale, _ := core.ParseLocale(v.Settings.Locale)
	for _, intent := range samples {
		family, _ := family(intent.Key())
		v.Phrases = append(v.Phrases, Phrase{family, intent.Key(), intent.Text(locale)})
	}
	s := m.readStatus(now)
	assets := m.packs.Complete
	if s != nil {
		assets = s.Assets
	} else {
		m.packs.Scan()
	}
	for _, code := range []string{"es", "en", "it", "pt-BR"} {
		if !assets[code] {
			v.MissingVoices = append(v.MissingVoices, code)
		}
	}
	if s != nil || !v.Settings.Enabled || !allowed(h) {
		m.since = time.Time{}
	} else if m.since.IsZero() {
		m.since = now
	}
	if s == nil {
		v.Starting = !m.since.IsZero() && now.Sub(m.since) < startWait
		return v
	}
	v.Running, v.Muted = true, s.Mute.Muted
	// Con otra tecla recién guardada, lo que diga de la anterior no vale.
	if state, ok := keyStates[s.Mute.State]; ok && s.Mute.Key == v.Settings.MuteKey {
		v.KeyState = state
	}
	return v
}
