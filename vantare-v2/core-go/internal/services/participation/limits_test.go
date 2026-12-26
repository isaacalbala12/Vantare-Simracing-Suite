package participation

import (
	"fmt"
	"strings"
	"testing"

	"vantare/core/internal/ipc"
	"vantare/core/internal/services"
	. "vantare/core/internal/services/servicestest"
)

func TestRemoteListsAndStatesAreBounded(t *testing.T) {
	at, version := "2026-10-14T00:00:00Z", "1.2.3"
	uuid := func(i int) string { return fmt.Sprintf("16100000-0000-4000-8000-%012d", i) }
	lists := func(questionnaires, contributions int) *ipc.Participation {
		var p ipc.Participation
		for i := range questionnaires {
			p.Questionnaires = append(p.Questionnaires, ipc.Questionnaire{ID: uuid(i), Version: "1", Title: "t", Question: "q"})
		}
		for i := range contributions {
			p.Contributions = append(p.Contributions, ipc.Contribution{ID: uuid(i), Title: "t", State: "received"})
		}
		return &p
	}
	if err := Validate(lists(10, 20)); err != nil {
		t.Fatal(err)
	}
	IsErr(t, Validate(lists(11, 0)), services.ErrTooLarge)
	IsErr(t, Validate(lists(0, 21)), services.ErrTooLarge)
	heavy := lists(10, 20)
	for i := range heavy.Contributions {
		heavy.Contributions[i].Body = strings.Repeat("€", 1000)
	}
	IsErr(t, Validate(heavy), services.ErrTooLarge)
	repeated := lists(0, 2)
	repeated.Contributions[1].ID = repeated.Contributions[0].ID
	IsErr(t, Validate(repeated), services.ErrProtocol)
	for name, c := range map[string]ipc.Contribution{
		"fixed sin versión":   {State: "fixed", UpdatedAt: &at},
		"versión sin fixed":   {State: "accepted", UpdatedAt: &at, FixedVersion: &version},
		"aviso sin resultado": {State: "received", UpdatedAt: &at, Notice: true},
		"estado ajeno":        {State: "otro"},
	} {
		c.ID, c.Title = uuid(1), "t"
		if Validate(&ipc.Participation{Contributions: []ipc.Contribution{c}}) == nil {
			t.Error(name)
		}
	}
}

func TestScoreOutOfRangeNeverLeaves(t *testing.T) {
	for _, score := range []uint8{0, 6} {
		_, err := Execute(nil, "testers", ipc.ServicesCommand{Command: ipc.ServicesCommandTestingAnswer, ID: id, Score: score})
		IsErr(t, err, services.ErrProtocol)
	}
}
