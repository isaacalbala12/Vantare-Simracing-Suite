// Package reportv2 es el único cuerpo versionado de informe que sale de services.
package reportv2

import (
	"encoding/json"
	"strings"

	"vantare/core/internal/ipc"
	"vantare/core/internal/services"
)

const hex = "0123456789abcdefABCDEF"

// KeyFromID es la clave de idempotencia de un informe con identificador propio.
func KeyFromID(id string) string { return "draft_" + services.ContentHash([]byte(id)) }

// IDFromKey deriva un UUID estable de la clave de un borrador.
func IDFromKey(key string) (string, error) {
	h, ok := strings.CutPrefix(key, "draft_")
	if !ok || len(h) != 64 || strings.Trim(h, hex) != "" {
		return "", services.ErrProtocol
	}
	u := []byte(h[:32])
	u[12], u[16] = '4', '8'
	s := string(u)
	return s[:8] + "-" + s[8:12] + "-" + s[12:16] + "-" + s[16:20] + "-" + s[20:], nil
}

// ValidID exige un UUID de versión 1 a 5 y variante RFC.
func ValidID(id string) bool {
	if len(id) != 36 {
		return false
	}
	for i, c := range []byte(id) {
		ok := strings.IndexByte(hex, c) >= 0
		switch i {
		case 8, 13, 18, 23:
			ok = c == '-'
		case 14:
			ok = c >= '1' && c <= '5'
		case 19:
			ok = strings.IndexByte("89ab", c) >= 0
		}
		if !ok {
			return false
		}
	}
	return true
}

// Build arma el cuerpo: context y attachments nil dan la variante simple, solo
// context la de diagnóstico y ambos la de triage, que puede llevar además los
// datos del informe al que pertenece el registro.
func Build(reportID, channel, title, body, key string, context, attachments, report any) (ipc.ReportV2, error) {
	var none ipc.ReportV2
	if channel != "nightly" && channel != "testers" && channel != "master" || !ValidID(reportID) ||
		!strings.HasPrefix(key, "draft_") || len(key) != 70 {
		return none, services.ErrProtocol
	}
	out := ipc.ReportV2{
		ContractVersion: "testing.report.v2", ReportID: reportID, Channel: channel, Title: title,
		Body: body, Consent: true, IdempotencyKey: key, Variant: "simple",
	}
	raw := func(value any) (*json.RawMessage, error) {
		if value == nil {
			return nil, nil
		}
		data, err := json.Marshal(value)
		if err != nil {
			return nil, services.ErrProtocol
		}
		message := json.RawMessage(data)
		return &message, nil
	}
	var err error
	if out.Context, err = raw(context); err != nil {
		return none, err
	}
	if out.Attachments, err = raw(attachments); err != nil {
		return none, err
	}
	if out.Report, err = raw(report); err != nil {
		return none, err
	}
	switch {
	case attachments != nil:
		out.Variant = "triage"
	case context != nil:
		out.Variant = "diagnostic"
	}
	return out, nil
}
