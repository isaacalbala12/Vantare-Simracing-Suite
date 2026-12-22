// Package triage prepara la contribución automática de un tester. La prosa local
// nunca cruza este puente.
package triage

import (
	"bytes"
	"encoding/json"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"

	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/hubhost/testing"
	"vantare/core/internal/ipc"
	"vantare/core/internal/jsonx"
	"vantare/core/internal/services"
)

const (
	previewLimit = ipc.MaxFrame
	privateText  = "[contenido retirado por privacidad]"
)

// items va en el orden del enum de Rust; keys son las claves de consentimiento.
var items = []ipc.TriageItem{ipc.TriageItemSystem, ipc.TriageItemSession, ipc.TriageItemAppLog,
	ipc.TriageItemTelemetryFragment, ipc.TriageItemPosthogSession}

var keys = []string{"system", "telemetry_summary", "app_log", "telemetry_fragment", "posthog_session"}

// Preview es el paquete exacto que se enviaría.
type Preview struct {
	ID      string `json:"id"`
	Payload string `json:"payload"`
}

type previewReply struct {
	Value Preview `json:"value"`
}

type sentReply struct {
	Value testing.View `json:"value"`
}

type prepareParams struct {
	Selection ipc.TriageSelection `json:"selection"`
	Consent   bool                `json:"consent"`
}

type sendParams struct {
	PreviewID string `json:"previewId"`
	Consent   bool   `json:"consent"`
}

// Module atiende triage.*.
type Module struct{}

func (Module) Methods() []string { return []string{"triage.prepare", "triage.send"} }
func (Module) Topics() []string  { return nil }

// Request implementa [module.Module].
func (Module) Request(h module.Host, _ uint32, method string, data json.RawMessage) (any, error) {
	var prepare prepareParams
	var send sendParams
	var target any = &prepare
	if method == "triage.send" {
		target = &send
	}
	if err := module.Decode(data, target, "method"); err != nil {
		return nil, err
	}
	access := h.Status().Access
	if !testing.Allowed(access) || !access.Tester {
		return nil, module.ErrDenied
	}
	var command ipc.ServicesCommand
	switch {
	case method == "triage.prepare" && prepare.Consent:
		selected := slices.Clone(prepare.Selection.Items)
		slices.SortFunc(selected, func(a, b ipc.TriageItem) int { return slices.Index(items, a) - slices.Index(items, b) })
		if len(slices.Compact(selected)) != len(prepare.Selection.Items) {
			return nil, module.ErrRejected
		}
		if selected == nil {
			selected = []ipc.TriageItem{}
		}
		command = ipc.ServicesCommand{Command: ipc.ServicesCommandTriagePrepare, Selection: ipc.TriageSelection{Items: selected}, Consent: true}
	case method == "triage.send" && send.Consent && testing.PreviewID(send.PreviewID):
		command = ipc.ServicesCommand{Command: ipc.ServicesCommandTriageSend, PreviewID: send.PreviewID}
	default:
		return nil, module.ErrRejected
	}
	return &module.Remote{Command: command, Done: func(_ module.Host, value any, err error) (any, error) {
		if err != nil {
			return nil, err
		}
		reply, ok := value.(ipc.ServicesReply)
		if !ok {
			return nil, module.ErrRejected
		}
		if method == "triage.send" {
			view, err := testing.Participation(reply)
			if err != nil {
				return nil, err
			}
			return sentReply{view}, nil
		}
		if reply.Result != ipc.ServicesReplyTriagePreview {
			return nil, module.ErrRejected
		}
		preview, err := view(&reply.TriagePreviewPreview)
		if err != nil {
			return nil, err
		}
		return previewReply{preview}, nil
	}}, nil
}

// Comprobaciones cerradas sobre el JSON ya decodificado con json.Number.

func decode(data []byte) (v any, ok bool) {
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	if d.Decode(&v) != nil {
		return nil, false
	}
	_, err := d.Token()
	return v, err == io.EOF
}

func exact(v any, names ...string) (map[string]any, bool) {
	o, ok := v.(map[string]any)
	if !ok || len(o) != len(names) {
		return nil, false
	}
	for _, n := range names {
		if _, present := o[n]; !present {
			return nil, false
		}
	}
	return o, true
}

func array(v any, limit int, valid func(any) bool) bool {
	a, ok := v.([]any)
	return ok && len(a) <= limit && !slices.ContainsFunc(a, func(e any) bool { return !valid(e) })
}

func object(v any, valid func(string, any) bool) bool {
	o, ok := v.(map[string]any)
	if !ok {
		return false
	}
	for k, e := range o {
		if !valid(k, e) {
			return false
		}
	}
	return true
}

func oneOf(v any, options ...string) bool {
	s, ok := v.(string)
	return ok && slices.Contains(options, s)
}

func numeric(v any) bool {
	n, ok := v.(json.Number)
	if !ok {
		return false
	}
	f, err := n.Float64()
	return err == nil && !math.IsInf(f, 0) && f >= 0 && f <= 1e9
}

func bounded(v any) bool {
	n, ok := v.(json.Number)
	if !ok {
		return false
	}
	u, err := strconv.ParseUint(string(n), 10, 64)
	return err == nil && u <= 1_000_000_000
}

func digits(s string) bool { return s != "" && strings.Trim(s, "0123456789") == "" }

// timestamp es RFC 3339 con fecha real; admite el segundo 60.
func timestamp(v any) bool {
	s, ok := v.(string)
	if !ok || len(s) < 20 || len(s) > 35 || s[4] != '-' || s[7] != '-' || s[10] != 'T' || s[13] != ':' || s[16] != ':' {
		return false
	}
	var p [6]int
	for i, at := range [6][2]int{{0, 4}, {5, 7}, {8, 10}, {11, 13}, {14, 16}, {17, 19}} {
		part := s[at[0]:at[1]]
		if !digits(part) {
			return false
		}
		p[i], _ = strconv.Atoi(part)
	}
	year, month, day := p[0], p[1], p[2]
	if month < 1 || month > 12 {
		return false
	}
	days := []int{31, 28, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31}[month-1]
	if month == 2 && year%4 == 0 && (year%100 != 0 || year%400 == 0) {
		days = 29
	}
	if day < 1 || day > days || p[3] > 23 || p[4] > 59 || p[5] > 60 {
		return false
	}
	zone := s[19:]
	if fraction, ok := strings.CutPrefix(zone, "."); ok {
		at := strings.IndexAny(fraction, "Z+-")
		if at < 1 || at > 9 || !digits(fraction[:at]) {
			return false
		}
		zone = fraction[at:]
	}
	if zone == "Z" {
		return true
	}
	return len(zone) == 6 && (zone[0] == '+' || zone[0] == '-') && zone[3] == ':' &&
		digits(zone[1:3]) && digits(zone[4:]) && zone[1:3] <= "23" && zone[4:] <= "59"
}

func versionNumber(s string) bool {
	return digits(s) && len(s) <= 6 && (len(s) == 1 || s[0] != '0')
}

func numbers(s string) bool {
	return !slices.ContainsFunc(strings.Split(s, "."), func(p string) bool { return !versionNumber(p) })
}

func version(v any) bool {
	s, ok := v.(string)
	if !ok || len(s) > 64 {
		return false
	}
	if s == "otro" {
		return true
	}
	release, build, hasBuild := strings.Cut(s, "+")
	core, pre, hasPre := strings.Cut(release, "-")
	if len(strings.Split(core, ".")) != 3 || !numbers(core) || hasBuild && !numbers(build) {
		return false
	}
	if !hasPre {
		return true
	}
	channel, rest, more := strings.Cut(pre, ".")
	return oneOf(channel, "nightly", "testers", "alpha", "beta", "rc") && (!more || numbers(rest))
}

func system(v any) bool {
	return object(v, func(key string, v any) bool {
		switch key {
		case "os":
			return object(v, func(key string, v any) bool {
				switch key {
				case "name":
					return oneOf(v, "Windows", "Linux", "macOS", "otro")
				case "version":
					return version(v)
				case "build":
					s, ok := v.(string)
					return ok && (s == "otro" || digits(s) && len(s) <= 6)
				}
				return false
			})
		case "cpu":
			return object(v, func(key string, v any) bool { return key == "cores" && bounded(v) })
		case "gpu":
			return array(v, 8, func(v any) bool {
				o, ok := exact(v, "driver_version")
				return ok && version(o["driver_version"])
			})
		case "displays":
			return array(v, 16, func(v any) bool {
				return object(v, func(key string, v any) bool {
					switch key {
					case "width", "height", "hz", "dpi_scale":
						return numeric(v)
					case "primary":
						_, ok := v.(bool)
						return ok
					}
					return false
				})
			})
		case "ram_gb":
			return numeric(v)
		case "obs_active":
			_, ok := v.(bool)
			return ok
		case "overlays_active":
			return array(v, 5, func(v any) bool { return oneOf(v, "OBS", "Streamlabs", "SimHub", "CrewChief", "Vantare") })
		}
		return false
	})
}

func summary(v any) bool {
	if v == nil {
		return true
	}
	o, ok := exact(v, "errors", "events")
	return ok && array(o["errors"], 20, func(v any) bool {
		e, ok := exact(v, "type", "message", "fingerprint")
		fingerprint, isText := e["fingerprint"].(string)
		return ok && e["type"] == "ServicesCommandFailure" && e["message"] == e["type"] && isText && testing.PreviewID(fingerprint)
	}) && array(o["events"], 50, func(v any) bool {
		e, ok := exact(v, "name", "at")
		return ok && oneOf(e["name"], "ServicesCommandFailure", "ServicesCommandSuccess") && timestamp(e["at"])
	})
}

func contextOf(v any, channel string) bool {
	o, ok := exact(v, "app_version", "app_channel", "game", "game_version", "system", "telemetry_summary", "posthog_session_id", "consent")
	if !ok || !version(o["app_version"]) || o["app_channel"] != channel || !oneOf(o["game"], "lmu", "acc", "none") ||
		o["game_version"] != nil && !version(o["game_version"]) || !system(o["system"]) || !summary(o["telemetry_summary"]) ||
		o["posthog_session_id"] != nil {
		return false
	}
	consent, ok := exact(o["consent"], "version", "items", "accepted_at")
	if !ok || consent["version"] != "triage-v2" || !timestamp(consent["accepted_at"]) {
		return false
	}
	seen := map[any]bool{}
	return array(consent["items"], len(keys), func(v any) bool {
		if !oneOf(v, keys...) || seen[v] {
			return false
		}
		seen[v] = true
		return true
	})
}

func appLog(content string) bool {
	v, ok := decode([]byte(content))
	return ok && array(v, 300, func(v any) bool {
		r, ok := exact(v, "level", "module", "relative_ms")
		return ok && oneOf(r["level"], "INFO", "ERROR") && r["module"] == "services" && bounded(r["relative_ms"])
	})
}

// view valida el paquete y lo escribe de forma determinista.
func view(p *ipc.TriagePreview) (Preview, error) {
	context, ok := decode(p.Packet.Context)
	if !ok || !testing.PreviewID(p.ID) || !testing.ID(p.Packet.ID) || p.Channel != "testers" && p.Channel != "nightly" ||
		p.Packet.Title != privateText || p.Packet.Body != privateText || !contextOf(context, p.Channel) || len(p.Packet.Attachments) > 1 {
		return Preview{}, module.ErrRejected
	}
	attachments := []any{}
	for _, a := range p.Packet.Attachments {
		if a.Kind != "app_log" || len(a.Content) > previewLimit || a.Sha256 != services.ContentHash([]byte(a.Content)) || !appLog(a.Content) {
			return Preview{}, module.ErrRejected
		}
		attachments = append(attachments, map[string]any{"kind": a.Kind, "content": a.Content, "sha256": a.Sha256})
	}
	// Mapas: claves ordenadas, como la versión de Rust.
	raw, err := jsonx.Marshal(map[string]any{"p_id": p.Packet.ID, "p_channel": p.Channel, "p_title": p.Packet.Title,
		"p_body": p.Packet.Body, "p_context": context, "p_attachments": attachments})
	var pretty bytes.Buffer
	if err != nil || json.Indent(&pretty, raw, "", "  ") != nil || pretty.Len() > previewLimit {
		return Preview{}, module.ErrRejected
	}
	return Preview{p.ID, pretty.String()}, nil
}
