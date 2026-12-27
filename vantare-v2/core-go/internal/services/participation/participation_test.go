package participation

import (
	"strings"
	"testing"

	"vantare/core/internal/ipc"
	"vantare/core/internal/services"
	"vantare/core/internal/services/bridge"
	. "vantare/core/internal/services/servicestest"
	"vantare/core/internal/services/servicestest/fixture"
)

const id = "16100000-0000-4000-8000-000000000010"

func TestValidateRejectsBadRemoteData(t *testing.T) {
	at, version, bad := "2026-10-14T00:00:00Z", "1.2.3", "email@example.invalid"
	ok := func() ipc.Participation {
		return ipc.Participation{Contributions: []ipc.Contribution{{ID: id, Title: "Scroll", State: "fixed", UpdatedAt: &at, FixedVersion: &version, Notice: true}}}
	}
	data := ok()
	if err := Validate(&data); err != nil {
		t.Fatal(err)
	}
	data.Contributions[0].FixedVersion = &bad
	IsErr(t, Validate(&data), services.ErrProtocol)
	data = ok()
	data.Contributions[0].UpdatedAt = nil
	IsErr(t, Validate(&data), services.ErrProtocol)
	score := uint8(6)
	q := ipc.Questionnaire{ID: id, Version: "1", Title: "t", Question: "q", Score: &score}
	for _, list := range [][]ipc.Questionnaire{{q}, {{ID: id, Version: "1", Title: "t", Question: "q"}, {ID: id, Version: "1", Title: "t", Question: "q"}},
		{{ID: id, Version: "1", Title: "t", Question: "q", Note: strings.Repeat("a", 1001)}}} {
		if Validate(&ipc.Participation{Questionnaires: list}) == nil {
			t.Error(list)
		}
	}
}

func TestCommandsUseClosedIdentityFreePayloads(t *testing.T) {
	const account = `{"version":1,"account_id":"15350000-0000-0000-0000-000000000002","data_access_token":"data-fixture","expires_at":160}`
	empty := Reply{200, `{"questionnaires":[],"contributions":[]}`}
	s := Start(t, Reply{200, account}, Reply{200, "null"}, empty, Reply{200, "null"}, empty, Reply{200, "null"}, empty, Reply{403, "{}"})
	a := fixture.Account(t, s)
	h := HTTP(t)
	authorize, _ := services.ParseURL(s.URL("functions/v1/native-account-authorize"))
	cfg := &bridge.Config{Authorize: authorize, Supabase: s.Base, AnonKey: "public-fixture"}
	session, err := cfg.Open(h, a, 100)
	if err != nil {
		t.Fatal(err)
	}
	request := session.Request(h, cfg, a, 100)
	contribute := ipc.ServicesCommand{Command: ipc.ServicesCommandTestingContribute, ID: id, Title: "Scroll", Body: "Pasos", Consent: true}
	denied := contribute
	denied.Consent = false
	_, err = Execute(request, "master", denied)
	IsErr(t, err, services.ErrProtocol)
	_, err = Execute(request, "unknown", contribute)
	IsErr(t, err, services.ErrProtocol)
	for _, command := range []ipc.ServicesCommand{contribute,
		{Command: ipc.ServicesCommandTestingCredit, ID: id},
		{Command: ipc.ServicesCommandTestingNoticeRead, ID: id, UpdatedAt: "2026-10-14T00:00:00Z"}} {
		if _, err := Execute(request, "stable", command); err != nil {
			t.Fatal(command.Command, err)
		}
	}
	_, err = Execute(request, "testers", ipc.ServicesCommand{Command: ipc.ServicesCommandTestingAnswer, ID: id, Score: 5, Note: "Mi experiencia"})
	IsErr(t, err, services.ErrDenied)
	_, err = Execute(session.Request(h, cfg, a, 200), "testers", contribute)
	IsErr(t, err, services.ErrAuthentication)
	sent := s.Requests()
	want := `{"contract_version":"testing.report.v2","report_id":"` + id + `","channel":"master","title":"Informe estructurado","body":"Revisión humana pendiente","consent":true,"idempotency_key":"draft_`
	if sent[1].URI != "/functions/v1/testing-report-submit" || !strings.HasPrefix(sent[1].Body, want) || !strings.HasSuffix(sent[1].Body, `"variant":"simple"}`) ||
		sent[3].URI != "/rest/v1/rpc/testing_report_credit" || sent[5].URI != "/rest/v1/rpc/testing_report_notice_read" ||
		sent[7].Body != `{"p_id":"`+id+`","p_note":"Mi experiencia","p_score":5}` {
		t.Fatal(sent)
	}
	for _, r := range sent[1:] {
		if strings.Contains(r.Body, "account_id") || r.Header.Get("Authorization") != "Bearer data-fixture" {
			t.Fatal(r.Body)
		}
	}
}
