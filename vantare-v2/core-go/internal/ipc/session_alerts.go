package ipc

type SessionAlertsFeed struct {
	Version     uint8                   `json:"version" required:"true"`
	UpdatedAtMs uint64                  `json:"updatedAtMs" required:"true"`
	Events      Vec[SessionAlertsEvent] `json:"events" required:"true"`
}

func (v *SessionAlertsFeed) UnmarshalJSON(data []byte) error {
	type wire SessionAlertsFeed
	return decodeObject(data, (*wire)(v), true)
}

type SessionAlertsEvent struct {
	ID         string `json:"id" required:"true"`
	Label      string `json:"label" required:"true"`
	StartsAtMs uint64 `json:"startsAtMs" required:"true"`
}

func (v *SessionAlertsEvent) UnmarshalJSON(data []byte) error {
	type wire SessionAlertsEvent
	return decodeObject(data, (*wire)(v), true)
}
