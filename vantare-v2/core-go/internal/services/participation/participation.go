// Package participation es la participación de testers (testing.rs de Rust):
// RPC bajo demanda por el puente verificado.
package participation

import (
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"vantare/core/internal/hubhost/strict"
	"vantare/core/internal/ipc"
	"vantare/core/internal/jsonx"
	"vantare/core/internal/license"
	"vantare/core/internal/services"
	"vantare/core/internal/services/bridge"
	"vantare/core/internal/services/reportv2"
)

func text(value string, limit int, required bool) bool {
	return utf8.RuneCountInString(value) <= limit && !strings.ContainsRune(value, 0) &&
		(!required || strings.TrimSpace(value) != "")
}

func timestamp(value string) bool {
	_, err := time.Parse(time.RFC3339, value)
	return err == nil
}

func patchVersion(value string) bool {
	core, suffix, has := strings.Cut(value, "-")
	parts := strings.Split(core, ".")
	return len(value) <= 60 && (len(parts) == 3 || len(parts) == 4) &&
		!slices.ContainsFunc(parts, func(p string) bool { return p == "" || strings.Trim(p, "0123456789") != "" }) &&
		(!has || suffix != "" && strings.Trim(suffix, "abcdefghijklmnopqrstuvwxyz0123456789.-") == "")
}

// Validate acota lo remoto antes de entregarlo.
func Validate(data *ipc.Participation) error {
	if len(data.Questionnaires) > 10 || len(data.Contributions) > 20 {
		return services.ErrTooLarge
	}
	wire, err := jsonx.Marshal(data)
	if err != nil {
		return services.ErrProtocol
	}
	if len(wire) > 56*1024 {
		return services.ErrTooLarge
	}
	ids := map[string]bool{}
	for _, q := range data.Questionnaires {
		if !license.UUID(q.ID) || ids[q.ID] || !text(q.Version, 60, true) || !text(q.Title, 120, true) ||
			!text(q.Question, 500, true) || !text(q.Note, 1000, false) || q.Score != nil && (*q.Score < 1 || *q.Score > 5) {
			return services.ErrProtocol
		}
		ids[q.ID] = true
	}
	clear(ids)
	for _, c := range data.Contributions {
		if !license.UUID(c.ID) || ids[c.ID] || !text(c.Title, 120, true) || !text(c.Body, 1000, false) ||
			!slices.Contains([]string{"received", "reviewing", "accepted", "declined", "spam", "fixed"}, c.State) ||
			c.UpdatedAt != nil && !timestamp(*c.UpdatedAt) ||
			c.FixedVersion != nil && !patchVersion(*c.FixedVersion) ||
			(c.State == "fixed") != (c.FixedVersion != nil) ||
			c.Notice && c.State != "accepted" && c.State != "fixed" ||
			c.Notice && c.UpdatedAt == nil {
			return services.ErrProtocol
		}
		ids[c.ID] = true
	}
	return nil
}

func call(request *bridge.Request, path string, payload any) (*services.Response, error) {
	response, err := request.Post(path, payload)
	if err != nil {
		return nil, err
	}
	return response, response.Success()
}

// Execute aplica la orden y devuelve la participación vigente.
func Execute(request *bridge.Request, channel string, command ipc.ServicesCommand) (ipc.Participation, error) {
	var data ipc.Participation
	if channel == "stable" {
		channel = "master"
	}
	if channel != "nightly" && channel != "testers" && channel != "master" {
		return data, services.ErrProtocol
	}
	var path string
	var payload any
	switch command.Command {
	case ipc.ServicesCommandTestingRefresh:
	case ipc.ServicesCommandTestingAnswer:
		if !license.UUID(command.ID) || command.Score < 1 || command.Score > 5 || !text(command.Note, 1000, false) {
			return data, services.ErrProtocol
		}
		path, payload = "rest/v1/rpc/testing_answer_save", map[string]any{"p_id": command.ID, "p_score": command.Score, "p_note": command.Note}
	case ipc.ServicesCommandTestingContribute:
		if !command.Consent || !license.UUID(command.ID) || !text(command.Title, 120, true) || !text(command.Body, 1000, true) {
			return data, services.ErrProtocol
		}
		report, err := reportv2.Build(command.ID, channel, "Informe estructurado", "Revisión humana pendiente",
			reportv2.KeyFromID(command.ID), nil, nil)
		if err != nil {
			return data, err
		}
		path, payload = "functions/v1/testing-report-submit", report
	case ipc.ServicesCommandTestingCredit:
		if !license.UUID(command.ID) {
			return data, services.ErrProtocol
		}
		path, payload = "rest/v1/rpc/testing_report_credit", map[string]any{"p_id": command.ID, "p_consent": command.Consent}
	case ipc.ServicesCommandTestingNoticeRead:
		if !license.UUID(command.ID) || !timestamp(command.UpdatedAt) {
			return data, services.ErrProtocol
		}
		path, payload = "rest/v1/rpc/testing_report_notice_read", map[string]any{"p_id": command.ID, "p_updated_at": command.UpdatedAt}
	default:
		return data, services.ErrProtocol
	}
	if path != "" {
		if _, err := call(request, path, payload); err != nil {
			return data, err
		}
	}
	response, err := call(request, "rest/v1/rpc/testing_participation_current_v2", map[string]string{"p_channel": channel})
	if err != nil {
		return data, err
	}
	if strict.Unmarshal(response.Body, &data) != nil {
		return ipc.Participation{}, services.ErrProtocol
	}
	return data, Validate(&data)
}
