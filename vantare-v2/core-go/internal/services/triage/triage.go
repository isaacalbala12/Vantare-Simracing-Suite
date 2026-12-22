// Package triage prepara en local el paquete consentido y lo envía tal cual. El
// modelo nunca se ejecuta en el PC del tester.
package triage

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"vantare/core/internal/ipc"
	"vantare/core/internal/jsonx"
	"vantare/core/internal/services"
	"vantare/core/internal/services/bridge"
	"vantare/core/internal/services/participation"
	"vantare/core/internal/services/reportv2"
)

const (
	localTextLabel = "[contenido retirado por privacidad]"
	logWindow      = 1800
	logLimit       = 2000
	previewTTL     = 1800
)

type entry struct {
	at     uint64
	failed bool
}

type line struct {
	entry
	operation string
}

type prepared struct {
	account string
	until   uint64
	preview ipc.TriagePreview
}

// Triage guarda la última vista previa y 30 minutos de resultados propios.
type Triage struct {
	prepared *prepared
	logs     []line
	observe  func(system bool) (observed, error)
}

// Input es lo que escribe y consiente el tester.
type Input struct {
	Title, Body string
	Selection   ipc.TriageSelection
	Consent     bool
}

// Cancel olvida vista previa y registro.
func (t *Triage) Cancel() { t.prepared, t.logs = nil, nil }

// Record anota el resultado de una operación de servicios.
func (t *Triage) Record(now uint64, failed bool, operation string) {
	t.logs = append(t.logs, line{entry{now, failed}, operation})
	drop := 0
	for len(t.logs)-drop > logLimit || drop < len(t.logs) && now > t.logs[drop].at+logWindow {
		drop++
	}
	t.logs = slices.Delete(t.logs, 0, drop)
}

// recent va del más nuevo al más antiguo.
func (t *Triage) recent(now uint64) []entry {
	var out []entry
	for _, l := range slices.Backward(t.logs) {
		if now <= l.at+logWindow {
			out = append(out, l.entry)
		}
	}
	return out
}

func rfc3339(seconds uint64) (string, bool) {
	// Rango de chrono.
	if seconds > 8_210_266_876_799 {
		return "", false
	}
	return time.Unix(int64(seconds), 0).UTC().Format("2006-01-02T15:04:05-07:00"), true
}

// summary son resultados reales de las operaciones, con nombres cerrados.
func (t *Triage) summary(now uint64) any {
	recent := t.recent(now)
	if len(recent) == 0 {
		return nil
	}
	kind, fingerprint := errorFields("ServicesCommandFailure")
	failures, events := []any{}, []any{}
	for _, l := range recent {
		if l.failed && len(failures) < 20 {
			failures = append(failures, map[string]string{"type": kind, "message": kind, "fingerprint": fingerprint})
		}
	}
	for _, l := range recent[:min(len(recent), 50)] {
		at, ok := rfc3339(l.at)
		if !ok {
			continue
		}
		name := "ServicesCommandSuccess"
		if l.failed {
			name = "ServicesCommandFailure"
		}
		events = append(events, map[string]string{"name": name, "at": at})
	}
	slices.Reverse(events)
	return map[string]any{"errors": failures, "events": events}
}

type appLog struct {
	Level      string `json:"level"`
	Module     string `json:"module"`
	RelativeMs uint64 `json:"relative_ms"`
}

// Prepare observa el PC y arma el paquete exacto que se enviaría.
func (t *Triage) Prepare(account, channel string, input Input, now uint64) (ipc.TriagePreview, error) {
	var none ipc.TriagePreview
	t.prepared = nil
	if !input.Consent || channel != "testers" && channel != "nightly" {
		return none, services.ErrDenied
	}
	if utf8.RuneCountInString(input.Title) > 120 || utf8.RuneCountInString(input.Body) > 1000 ||
		strings.ContainsRune(input.Title, 0) || strings.ContainsRune(input.Body, 0) {
		return none, services.ErrProtocol
	}
	selected := func(item ipc.TriageItem) bool { return slices.Contains(input.Selection.Items, item) }
	observe := t.observe
	if observe == nil {
		observe = capture
	}
	seen, err := observe(selected(ipc.TriageItemSystem))
	if err != nil {
		return none, err
	}
	var summary any
	if selected(ipc.TriageItemSession) {
		summary = t.summary(now)
	}
	attachments := []ipc.TriageAttachment{}
	if selected(ipc.TriageItemAppLog) {
		var log []appLog
		for _, l := range t.recent(now) {
			if len(log) == 300 {
				break
			}
			level := "INFO"
			if l.failed {
				level = "ERROR"
			}
			log = append(log, appLog{level, "services", (now - min(now, l.at)) * 1000})
		}
		if len(log) > 0 {
			content, err := jsonx.Marshal(log)
			if err != nil {
				return none, services.ErrProtocol
			}
			attachments = append(attachments, ipc.TriageAttachment{Kind: "app_log", Content: string(content), Sha256: services.ContentHash(content)})
		}
	}
	accepted, ok := rfc3339(now)
	if !ok {
		return none, services.ErrClock
	}
	id, err := services.RandomID()
	if err != nil {
		return none, err
	}
	variant, err := strconv.ParseUint(id[16:17], 16, 8)
	if err != nil {
		return none, services.ErrProtocol
	}
	sys := map[string]any{}
	if selected(ipc.TriageItemSystem) {
		sys = system(seen.System)
	}
	var gameVersion any
	if seen.GameVersion != nil {
		gameVersion = version(*seen.GameVersion)
	}
	items := input.Selection.Items
	if items == nil {
		items = []ipc.TriageItem{}
	}
	context, err := jsonx.Marshal(map[string]any{
		"app_version": version(services.Version), "app_channel": channel, "game": seen.Game, "game_version": gameVersion,
		"system": sys, "telemetry_summary": summary, "posthog_session_id": nil,
		"consent": map[string]any{"version": "triage-v2", "items": items, "accepted_at": accepted},
	})
	if err != nil {
		return none, services.ErrProtocol
	}
	packet := ipc.TriagePacket{
		ID: id[:8] + "-" + id[8:12] + "-4" + id[13:16] + "-" + strconv.FormatUint(variant&3|8, 16) + id[17:20] + "-" + id[20:32],
		// SQL exige texto, pero la prosa del tester se queda en el equipo.
		Title: localTextLabel, Body: localTextLabel, Context: context, Attachments: attachments,
	}
	if err := fitHTTPBudget(&packet, channel); err != nil {
		return none, err
	}
	previewID, err := services.RandomID()
	if err != nil {
		return none, err
	}
	preview := ipc.TriagePreview{ID: previewID, Channel: channel, Packet: packet}
	t.prepared = &prepared{account, now + previewTTL, preview}
	return preview, nil
}

// Send envía exactamente lo consentido; ante una respuesta incierta lo conserva.
func (t *Triage) Send(request *bridge.Request, channel, id string, now uint64) (ipc.Participation, error) {
	var none ipc.Participation
	p := t.prepared
	if p == nil || p.preview.ID != id || p.account != request.AccountID() || p.preview.Channel != channel || now >= p.until {
		return none, services.ErrConflict
	}
	body, err := report(&p.preview.Packet, channel)
	if err != nil {
		return none, err
	}
	response, err := request.Post("functions/v1/testing-report-submit", body)
	if err != nil {
		return none, err
	}
	if err := response.Success(); err != nil {
		return none, err
	}
	data, err := participation.Execute(request, channel, ipc.ServicesCommand{Command: ipc.ServicesCommandTestingRefresh})
	if err != nil {
		return none, err
	}
	t.prepared = nil
	return data, nil
}

func report(packet *ipc.TriagePacket, channel string) (ipc.ReportV2, error) {
	return reportv2.Build(packet.ID, channel, packet.Title, packet.Body, reportv2.KeyFromID(packet.ID),
		json.RawMessage(packet.Context), packet.Attachments)
}

// fitHTTPBudget recorta los adjuntos por delante hasta que la RPC completa, con
// su escapado, cabe en el límite antes de pedir consentimiento.
func fitHTTPBudget(packet *ipc.TriagePacket, channel string) error {
	var failure error
	fits := func() bool {
		body, err := report(packet, channel)
		if err != nil {
			failure = err
			return false
		}
		data, err := jsonx.Marshal(body)
		if err != nil {
			failure = services.ErrProtocol
		}
		return err == nil && len(data) <= services.RequestLimit
	}
	if fits() {
		return nil
	}
	for i := range packet.Attachments {
		if failure != nil {
			return failure
		}
		a := &packet.Attachments[i]
		original := a.Content
		set := func(size int) {
			a.Content = tail(original, size)
			a.Sha256 = services.ContentHash([]byte(a.Content))
		}
		set(0)
		if !fits() {
			continue
		}
		low, high := 0, len(original)
		for low < high {
			mid := low + (high-low+1)/2
			set(mid)
			if fits() {
				low = mid
			} else {
				high = mid - 1
			}
		}
		set(low)
		return failure
	}
	if failure != nil {
		return failure
	}
	return services.ErrTooLarge
}

func tail(text string, limit int) string {
	start := max(len(text)-limit, 0)
	for start < len(text) && !utf8.RuneStart(text[start]) {
		start++
	}
	return text[start:]
}
