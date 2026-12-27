package calendar

import (
	"encoding/json"
	"testing"

	"vantare/core/internal/hubhost/corpustest"
	"vantare/core/internal/hubhost/module"
)

func TestCorpus(t *testing.T) {
	for _, m := range corpustest.Messages(t, "calendar") {
		var target any
		switch {
		case m.Where == "request":
			var fields map[string]any
			_ = json.Unmarshal(m.Body, &fields)
			fields["method"] = m.Name
			raw, _ := json.Marshal(fields)
			if _, err := orders.Read(m.Name, raw); err != nil {
				t.Errorf("%s: %v %s", m.Name, err, raw)
			}
			continue
		case m.Where == "failure" && m.Name == "calendarConflict":
			target = &conflictData{}
		case m.Where == "failure":
			continue
		case m.Name == "calendarRefreshed":
			target = &refreshed{}
		case m.Name == "calendarNotice":
			target = &module.Value[Notice]{}
		case m.Name == "calendarLaunch" || m.Name == "calendar.launchCancel":
			target = &module.Value[LaunchView]{}
		case m.Name == "calendar.launchArm":
			target = &armReply{}
		case m.Name == "calendar.noticeTest":
			target = &acceptedReply{}
		case m.Name == "calendar.icsPrepare":
			target = &module.Value[ICSView]{}
		case m.Name == "calendar.icsExport" || m.Name == "calendar.icsReplace":
			target = &struct {
				Status         string  `json:"status"`
				ConfirmationID *string `json:"confirmationId,omitempty"`
			}{}
		case m.Name == "calendar.historyLoad":
			target = &module.Value[History]{}
		case m.Name == "calendar.load" || m.Name == "calendar.refresh":
			target = &module.Value[View]{}
		default:
			target = &module.Value[ConfigView]{}
		}
		corpustest.Roundtrip(t, m.Where+" "+m.Name, m.Body, target)
	}
}
