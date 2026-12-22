package ipc

type EngineerFamilies struct {
	Fuel     bool `json:"fuel" required:"true"`
	Flags    bool `json:"flags" required:"true"`
	Pitstops bool `json:"pitstops" required:"true"`
	Laps     bool `json:"laps" required:"true"`
}

func (v *EngineerFamilies) UnmarshalJSON(data []byte) error {
	type wire EngineerFamilies
	return decodeObject(data, (*wire)(v), true)
}

type EngineerSettings struct {
	Version  uint8            `json:"version" required:"true"`
	Enabled  bool             `json:"enabled" required:"true"`
	Locale   string           `json:"locale" required:"true"`
	Voice    bool             `json:"voice" required:"true"`
	Families EngineerFamilies `json:"families" required:"true"`
}

func (v *EngineerSettings) UnmarshalJSON(data []byte) error {
	type wire EngineerSettings
	return decodeObject(data, (*wire)(v), true)
}

type EngineerMessage struct {
	Epoch    uint64 `json:"epoch" required:"true"`
	Sequence uint64 `json:"sequence" required:"true"`
	Intent   string `json:"intent" required:"true"`
	Locale   string `json:"locale" required:"true"`
	Text     string `json:"text" required:"true"`
}

func (v *EngineerMessage) UnmarshalJSON(data []byte) error {
	type wire EngineerMessage
	return decodeObject(data, (*wire)(v), true)
}

type EngineerStatus struct {
	Version     uint8            `json:"version" required:"true"`
	Active      bool             `json:"active" required:"true"`
	PID         uint32           `json:"pid" required:"true"`
	Settings    EngineerSettings `json:"settings" required:"true"`
	Assets      map[string]bool  `json:"assets" required:"true"`
	LastMessage *EngineerMessage `json:"last_message"`
	Error       *string          `json:"error"`
}

func (v *EngineerStatus) UnmarshalJSON(data []byte) error {
	type wire EngineerStatus
	return decodeObject(data, (*wire)(v), true)
}

type EngineerConnection string

const (
	EngineerConnectionWaiting      EngineerConnection = "waiting"
	EngineerConnectionLive         EngineerConnection = "live"
	EngineerConnectionStale        EngineerConnection = "stale"
	EngineerConnectionDisconnected EngineerConnection = "disconnected"
)

func (v *EngineerConnection) UnmarshalJSON(data []byte) error {
	return decodeEnum(data, v, "", EngineerConnectionWaiting, EngineerConnectionLive, EngineerConnectionStale, EngineerConnectionDisconnected)
}

type Spotter string

const (
	SpotterDisabled           Spotter = "disabled"
	SpotterWaitingSource      Spotter = "waiting_source"
	SpotterWaitingPlayer      Spotter = "waiting_player"
	SpotterWaitingPitLane     Spotter = "waiting_pit_lane"
	SpotterWaitingLowSpeed    Spotter = "waiting_low_speed"
	SpotterUnavailableSpatial Spotter = "unavailable_spatial"
	SpotterReady              Spotter = "ready"
)

func (v *Spotter) UnmarshalJSON(data []byte) error {
	return decodeEnum(data, v, "", SpotterDisabled, SpotterWaitingSource, SpotterWaitingPlayer, SpotterWaitingPitLane, SpotterWaitingLowSpeed, SpotterUnavailableSpatial, SpotterReady)
}

type VoiceEngine string

const (
	VoiceEngineCachedClipsWinmm VoiceEngine = "cached_clips_winmm"
	VoiceEngineUnavailable      VoiceEngine = "unavailable"
)

func (v *VoiceEngine) UnmarshalJSON(data []byte) error {
	return decodeEnum(data, v, "", VoiceEngineCachedClipsWinmm, VoiceEngineUnavailable)
}

type CachedVoice struct {
	Locale         string `json:"locale" required:"true"`
	Voice          string `json:"voice" required:"true"`
	ClipsAvailable bool   `json:"clips_available" required:"true"`
}

func (v *CachedVoice) UnmarshalJSON(data []byte) error {
	type wire CachedVoice
	return decodeObject(data, (*wire)(v), true)
}

type VoiceStatus struct {
	Engine          VoiceEngine   `json:"engine" required:"true"`
	ClipsConfigured bool          `json:"clips_configured" required:"true"`
	SelectedVoice   string        `json:"selected_voice" required:"true"`
	CachedVoices    []CachedVoice `json:"cached_voices" required:"true"`
	Error           *string       `json:"error"`
}

func (v *VoiceStatus) UnmarshalJSON(data []byte) error {
	type wire VoiceStatus
	return decodeObject(data, (*wire)(v), true)
}

type AudioOutcome string

const (
	AudioOutcomeDisabled    AudioOutcome = "disabled"
	AudioOutcomeStarted     AudioOutcome = "started"
	AudioOutcomeFinished    AudioOutcome = "finished"
	AudioOutcomeCancelled   AudioOutcome = "cancelled"
	AudioOutcomeMissing     AudioOutcome = "missing"
	AudioOutcomeUnavailable AudioOutcome = "unavailable"
	AudioOutcomeFailed      AudioOutcome = "failed"
)

func (v *AudioOutcome) UnmarshalJSON(data []byte) error {
	return decodeEnum(data, v, "", AudioOutcomeDisabled, AudioOutcomeStarted, AudioOutcomeFinished, AudioOutcomeCancelled, AudioOutcomeMissing, AudioOutcomeUnavailable, AudioOutcomeFailed)
}

type Delivery struct {
	ID           uint64          `json:"id" required:"true"`
	Message      EngineerMessage `json:"message" required:"true"`
	TextEmitted  bool            `json:"text_emitted" required:"true"`
	Audio        AudioOutcome    `json:"audio" required:"true"`
	SelectedAtMs uint64          `json:"selected_at_ms" required:"true"`
}

func (v *Delivery) UnmarshalJSON(data []byte) error {
	type wire Delivery
	return decodeObject(data, (*wire)(v), true)
}

type DeliveryStatus struct {
	Pending        uint       `json:"pending" required:"true"`
	Speaking       bool       `json:"speaking" required:"true"`
	TextEnabled    bool       `json:"text_enabled" required:"true"`
	VoiceRequested bool       `json:"voice_requested" required:"true"`
	History        []Delivery `json:"history" required:"true"`
	Evicted        uint64     `json:"evicted" required:"true"`
}

func (v *DeliveryStatus) UnmarshalJSON(data []byte) error {
	type wire DeliveryStatus
	return decodeObject(data, (*wire)(v), true)
}

type EngineerRuntimeStatus struct {
	InstanceMs               uint64             `json:"instance_ms" required:"true"`
	HeartbeatMs              uint64             `json:"heartbeat_ms" required:"true"`
	Connection               EngineerConnection `json:"connection" required:"true"`
	Epoch                    *uint64            `json:"epoch"`
	TelemetryPlayerAvailable bool               `json:"telemetry_player_available" required:"true"`
	Spotter                  Spotter            `json:"spotter" required:"true"`
	Voice                    VoiceStatus        `json:"voice" required:"true"`
	Delivery                 DeliveryStatus     `json:"delivery" required:"true"`
}

func (v *EngineerRuntimeStatus) UnmarshalJSON(data []byte) error {
	type wire EngineerRuntimeStatus
	return decodeObject(data, (*wire)(v), true)
}

type EngineerReport struct {
	Status  EngineerStatus         `json:"status" required:"true"`
	Runtime *EngineerRuntimeStatus `json:"runtime"`
}

func (v *EngineerReport) UnmarshalJSON(data []byte) error {
	type wire EngineerReport
	return decodeObject(data, (*wire)(v), true)
}
