package diagnostics

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"vantare/core/internal/guard"
	"vantare/core/internal/hubhost/strict"
	"vantare/core/internal/jsonx"
	"vantare/core/internal/services"
)

// Nombres de evento.
const (
	UsageOptIn                = "usage_opt_in"
	AppStarted                = "app_started"
	LiveSessionStarted        = "live_session_started"
	LayoutWidgets             = "layout_widgets"
	PageViewed                = "page_viewed"
	PageUsage                 = "page_usage"
	WidgetUsage               = "widget_usage"
	FeatureUsed               = "feature_used"
	InstallationObserved      = "installation_observed"
	AccountSignedIn           = "account_signed_in"
	CommercialLicenseObserved = "commercial_license_observed"
)

// Usage es un evento de una lista cerrada; Event dice qué campos cuentan.
type Usage struct {
	Event           string
	Version         string
	Channel         string
	Simulator       string
	WidgetTypes     []string
	Page            string
	WidgetType      string
	Feature         string
	DurationSeconds uint64
}

var eventFields = map[string][]string{
	UsageOptIn: {}, AppStarted: {"version", "channel"}, LiveSessionStarted: {"simulator"},
	LayoutWidgets: {"widget_types"}, PageViewed: {"page"}, PageUsage: {"page", "duration_seconds"},
	WidgetUsage: {"widget_type", "duration_seconds"}, FeatureUsed: {"feature"}, InstallationObserved: {},
	AccountSignedIn: {}, CommercialLicenseObserved: {},
}

func (u *Usage) field(name string) any {
	switch name {
	case "version":
		return &u.Version
	case "channel":
		return &u.Channel
	case "simulator":
		return &u.Simulator
	case "widget_types":
		return &u.WidgetTypes
	case "page":
		return &u.Page
	case "widget_type":
		return &u.WidgetType
	case "feature":
		return &u.Feature
	}
	return &u.DurationSeconds
}

func (u Usage) properties() map[string]any {
	out := map[string]any{}
	for _, name := range eventFields[u.Event] {
		out[name] = u.field(name)
	}
	if u.Event == LayoutWidgets && u.WidgetTypes == nil {
		out["widget_types"] = []string{}
	}
	return out
}

func (u Usage) MarshalJSON() ([]byte, error) {
	return jsonx.Marshal(struct {
		Event      string         `json:"event"`
		Properties map[string]any `json:"properties"`
	}{u.Event, u.properties()})
}

func (u *Usage) UnmarshalJSON(data []byte) error {
	var wire struct {
		Event      string                     `json:"event"`
		Properties map[string]json.RawMessage `json:"properties"`
	}
	if err := strict.Unmarshal(data, &wire); err != nil {
		return err
	}
	names, ok := eventFields[wire.Event]
	if !ok || wire.Properties == nil || len(wire.Properties) != len(names) {
		return services.ErrProtocol
	}
	out := Usage{Event: wire.Event}
	for _, name := range names {
		value, ok := wire.Properties[name]
		if !ok || string(value) == "null" || strict.Unmarshal(value, out.field(name)) != nil {
			return services.ErrProtocol
		}
	}
	*u = out
	return nil
}

var (
	pages = []string{"home", "workshop", "studio", "launcher", "calendar", "strategy", "engineer", "analysis",
		"testing", "roadmap", "account", "licenses", "notifications", "settings"}
	features = []string{"widget_added", "launch_profile", "strategy_recalculated", "report_sent", "checkout_opened"}
	// Solo nombres del catálogo; nunca IDs libres ni datos del piloto.
	widgetTypes = []string{"standings", "radar", "pedals", "delta", "car-damage-visual", "input-telemetry",
		"multiclass-relative", "broadcast-tower", "delta-trace", "track-map", "track-weather", "car-damage-numbers",
		"head-to-head", "fuel-strategy", "pedals-telemetry", "relative", "racing-flags", "fastest-lap"}
)

func (u Usage) valid() bool {
	duration := u.DurationSeconds >= 1 && u.DurationSeconds <= 60
	widget := func(t string) bool { return slices.Contains(widgetTypes, t) }
	switch u.Event {
	case AppStarted:
		return len(u.Version) <= 64 && CleanPaths(u.Version) == u.Version &&
			strings.Trim(u.Version, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789.-+") == "" &&
			slices.Contains([]string{"nightly", "testers", "master", "beta", "development", "unknown"}, u.Channel)
	case LiveSessionStarted:
		return u.Simulator == "lmu" || u.Simulator == "acc"
	case LayoutWidgets:
		return len(u.WidgetTypes) <= 32 && !slices.ContainsFunc(u.WidgetTypes, func(t string) bool { return !widget(t) })
	case PageViewed:
		return slices.Contains(pages, u.Page)
	case PageUsage:
		return slices.Contains(pages, u.Page) && duration
	case WidgetUsage:
		return widget(u.WidgetType) && duration
	case FeatureUsed:
		return slices.Contains(features, u.Feature)
	}
	_, known := eventFields[u.Event]
	return known
}

type crash struct {
	Generation uint64   `json:"generation" strict:"default"`
	Binary     string   `json:"binary"`
	Version    string   `json:"version"`
	Message    string   `json:"message"`
	Backtrace  string   `json:"backtrace"`
	Timestamp  uint64   `json:"timestamp"`
	Frames     []uint64 `json:"frames" strict:"default"`
}

type pendingUsage struct {
	Generation uint64 `json:"generation"`
	Usage      Usage  `json:"usage"`
}

// queue publica solo documentos completos; el enlace duro reserva cada slot
// sin reemplazar el de otro productor.
func queue(root, folder string, value any) error {
	data, err := jsonx.Marshal(value)
	if err != nil {
		return services.ErrProtocol
	}
	if len(data) > fileLimit {
		return services.ErrTooLarge
	}
	dir := filepath.Join(root, folder)
	if os.MkdirAll(dir, 0o700) != nil {
		return services.ErrStorage
	}
	name, err := services.RandomID()
	if err != nil {
		return err
	}
	temporary := filepath.Join(dir, name+".tmp")
	if err := writeNew(temporary, data); err != nil {
		return err
	}
	defer func() {
		if err := remove(temporary); err != nil {
			fmt.Fprintln(os.Stderr, "diagnóstico: limpiar temporal de cola")
		}
	}()
	for n := range queueLimit {
		err := os.Link(temporary, slot(root, folder, n))
		if err == nil {
			return nil
		}
		if !errors.Is(err, fs.ErrExist) {
			return services.ErrStorage
		}
	}
	return services.ErrTooLarge
}

// authorized escribe bajo el cerrojo si el permiso sigue en la generación leída.
func authorized(root string, generation uint64, allowed func(Privacy) bool, write func() error) error {
	unlock, err := consentLock(root)
	if err != nil {
		return err
	}
	defer unlock()
	current, err := Load(root)
	if err != nil || !allowed(current) || current.Generation != generation {
		return err
	}
	return write()
}

// writeCrash guarda direcciones numéricas: nunca símbolos, mensajes ni rutas.
func writeCrash(root string) error {
	p, err := Load(root)
	if err != nil || !p.Crashes {
		return err
	}
	return authorized(root, p.Generation, func(p Privacy) bool { return p.Crashes }, func() error {
		var pcs [64]uintptr
		frames := []uint64{}
		for _, pc := range pcs[:runtime.Callers(1, pcs[:])] {
			frames = append(frames, uint64(pc))
		}
		version := CleanPaths(services.Version)
		return queue(root, "crashes", crash{p.Generation, "native", version[:min(len(version), 64)], "native_panic", "",
			uint64(max(time.Now().Unix(), 0)), frames})
	})
}

func init() {
	guard.Record = func(value any) {
		// CapturePanic anota el fallo y lo relanza.
		defer func() { _ = recover() }()
		defer CapturePanic()
		panic(value)
	}
}

// CapturePanic se usa con defer: anota el fallo y deja seguir el pánico.
func CapturePanic() {
	value := recover()
	if value == nil {
		return
	}
	if Configured() {
		root, err := DataRoot()
		if err == nil {
			err = writeCrash(root)
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, "diagnóstico local:", err)
		}
	}
	panic(value)
}

// Configured: sin clave de compilación no se captura ni se usa la red.
func Configured() bool { return strings.TrimSpace(services.PostHogKey) != "" }

func local(write func(root string) error) {
	if !Configured() {
		return
	}
	root, err := DataRoot()
	if err == nil {
		err = write(root)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "diagnóstico local:", err)
	}
}

// Record encola un evento si hay permiso de uso.
func Record(event Usage) { local(func(root string) error { return enqueue(root, event) }) }

// RecordOnce es una observación consentida por instalación.
func RecordOnce(event Usage) { local(func(root string) error { return enqueueOnce(root, event) }) }

func queueUsage(root string, event Usage, generation uint64) error {
	if !event.valid() {
		return services.ErrProtocol
	}
	return queue(root, "usage", pendingUsage{generation, event})
}

func usageAllowed(p Privacy) bool { return p.Usage }

func enqueue(root string, event Usage) error {
	p, err := Load(root)
	if err != nil || !p.Usage {
		return err
	}
	if !event.valid() {
		return services.ErrProtocol
	}
	return authorized(root, p.Generation, usageAllowed, func() error { return queueUsage(root, event, p.Generation) })
}

func mark(path string) error {
	file, err := os.Create(path)
	if err != nil {
		return services.ErrStorage
	}
	if errors.Join(file.Sync(), file.Close()) != nil {
		return services.ErrStorage
	}
	return nil
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func enqueueOnce(root string, event Usage) error {
	p, err := Load(root)
	if err != nil || !p.Usage {
		return err
	}
	marker, ok := map[string]string{
		UsageOptIn: "usage-opt-in-v1", InstallationObserved: "installation-observed-v1",
		AccountSignedIn: "account-observed-v1", CommercialLicenseObserved: "commercial-license-observed-v1",
	}[event.Event]
	return authorized(root, p.Generation, usageAllowed, func() error {
		if !ok {
			return services.ErrProtocol
		}
		marker = filepath.Join(root, marker)
		if exists(marker) {
			return nil
		}
		// Services puede confirmar la cuenta antes de que se abra el Hub:
		// la primera observación se reserva bajo el mismo cerrojo.
		installation := filepath.Join(root, "installation-observed-v1")
		if event.Event != InstallationObserved && event.Event != UsageOptIn && !exists(installation) {
			if err := queueUsage(root, Usage{Event: InstallationObserved}, p.Generation); err != nil {
				return err
			}
			if err := mark(installation); err != nil {
				return err
			}
		}
		if err := queueUsage(root, event, p.Generation); err != nil {
			return err
		}
		return mark(marker)
	})
}
