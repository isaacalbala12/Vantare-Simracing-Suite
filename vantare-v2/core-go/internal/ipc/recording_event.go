package ipc

type RecordingEvent struct {
	StartedAtMs uint64              `json:"startedAtMs" required:"true"`
	State       RecordingEventState `json:"state" required:"true"`
}

type RecordingEventState string

const (
	RecordingEventStateDegraded   RecordingEventState = "degraded"
	RecordingEventStateStopped    RecordingEventState = "stopped"
	RecordingEventStateNotStarted RecordingEventState = "notStarted"
)

func (v *RecordingEventState) UnmarshalJSON(data []byte) error {
	return decodeEnum(data, v, "", RecordingEventStateDegraded, RecordingEventStateStopped, RecordingEventStateNotStarted)
}
