// Package diagnostics enseña solo estados observados y permitidos: nunca rutas,
// credenciales ni textos de los servicios.
package diagnostics

import (
	"bytes"
	"encoding/json"
	"slices"

	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/jsonx"
	"vantare/core/internal/services"
)

// Arch y OS son los nombres que espera la pantalla (los de Rust).
const (
	OS   = "windows"
	Arch = "x86_64"
)

// View es la pantalla de Diagnóstico.
type View struct {
	Version           string                   `json:"version"`
	Os                string                   `json:"os"`
	Arch              string                   `json:"arch"`
	Core              module.CoreStatus        `json:"core"`
	SettingsProtected bool                     `json:"settingsProtected"`
	Events            []module.DiagnosticEntry `json:"events"`
	Report            *string                  `json:"report" strict:"required"`
}

type viewReply struct {
	Value View `json:"value"`
}

type copyReply struct {
	Text string `json:"text"`
}

// Module atiende diagnostics.*.
type Module struct {
	// Protected dice si los ajustes están protegidos (nil: no).
	Protected func() bool
}

func (*Module) Methods() []string {
	return []string{"diagnostics.get", "diagnostics.prepare", "diagnostics.copy"}
}
func (*Module) Topics() []string { return nil }

// Observe es el estado actual; también lo usa el informe local.
func Observe(h module.Host, protected bool) View {
	observed := h.Observed()
	events := slices.Clone(observed.Events)
	if events == nil {
		events = []module.DiagnosticEntry{}
	}
	return View{services.Version, OS, Arch, h.Status(), protected, events, observed.Report}
}

// Channel es el canal de la build.
func Channel() string {
	if services.Channel == "" {
		return "development"
	}
	return services.Channel
}

// report escribe el informe copiable, con todas las claves ordenadas.
func report(view View) (string, error) {
	view.Report = nil
	raw, err := jsonx.Marshal(view)
	if err != nil {
		return "", err
	}
	var observed map[string]any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&observed); err != nil {
		return "", err
	}
	raw, err = jsonx.Marshal(map[string]any{"schemaVersion": 1, "channel": Channel(), "observed": observed,
		"uninstrumentedSections": []string{"studio", "analysis"}})
	if err != nil {
		return "", err
	}
	var pretty bytes.Buffer
	if err := json.Indent(&pretty, raw, "", "  "); err != nil {
		return "", err
	}
	return pretty.String(), nil
}

// Request implementa [module.Module].
func (m *Module) Request(h module.Host, _ uint32, method string, data json.RawMessage) (any, error) {
	if err := module.Decode(data, &struct{}{}, "method"); err != nil {
		return nil, err
	}
	protected := m.Protected != nil && m.Protected()
	switch method {
	case "diagnostics.prepare":
		text, err := report(Observe(h, protected))
		if err != nil {
			return nil, module.ErrIO
		}
		h.Observed().Report = &text
	case "diagnostics.copy":
		if text := h.Observed().Report; text != nil {
			return copyReply{*text}, nil
		}
		return nil, module.ErrUnsupported
	}
	return viewReply{Observe(h, protected)}, nil
}
