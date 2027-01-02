package ipc

import (
	"encoding/json"
	"path/filepath"
	"strings"
)

type EngineerFamilies struct {
	Fuel     bool `json:"fuel" required:"true"`
	Flags    bool `json:"flags" required:"true"`
	Pitstops bool `json:"pitstops" required:"true"`
	Laps     bool `json:"laps" required:"true"`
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
	// Rust lo lee como Value: en una clave repetida gana la última.
	data, err := normalizeValue(data)
	if err != nil {
		return err
	}
	return strictJSON(data, (*wire)(v))
}

// EngineerSettings2 es engineer-2.json. El v1 (engineer.json) solo se lee: la
// versión anterior de Vantare lo encuentra intacto.
type EngineerSettings2 struct {
	Version  uint8            `json:"version" required:"true"`
	Enabled  bool             `json:"enabled" required:"true"`
	Locale   string           `json:"locale" required:"true"`
	Families EngineerFamilies `json:"families" required:"true"`
	Spotter  bool             `json:"spotter" required:"true"`
	Strategy bool             `json:"strategy" required:"true"`
	Volume   uint8            `json:"volume" required:"true"` // 0 a 100; 0 = sin voz
	MuteKey  string           `json:"mute_key" required:"true"`
	Restart  uint64           `json:"restart" required:"true"` // lo sube «Volver a arrancarlo»
	// RadioEffect va de 0 a 100. No es obligatorio: un archivo guardado antes de
	// que existiera se lee entero y toma DefaultRadioEffect.
	RadioEffect uint8 `json:"radio_effect"`
	// Chatter es cuánto habla: "low" (Poco), "normal" o "high" (Mucho). Vacío es
	// Normal y no se escribe: un archivo sin él queda como estaba.
	Chatter string `json:"chatter,omitempty"`
}

// DefaultRadioEffect es el efecto de radio de quien no lo ha elegido.
const DefaultRadioEffect = 10

func (v *EngineerSettings2) UnmarshalJSON(data []byte) error {
	type wire EngineerSettings2
	data, err := normalizeValue(data)
	if err != nil {
		return err
	}
	var present map[string]json.RawMessage
	if err := json.Unmarshal(data, &present); err != nil {
		return err
	}
	if _, hasOld := present["radio_noise"]; hasOld {
		// Campo antiguo: se acepta y se ignora para pasar del 30 de fábrica al 10.
		delete(present, "radio_noise")
		if data, err = json.Marshal(present); err != nil {
			return err
		}
	}
	var read wire
	if err := strictJSON(data, &read); err != nil {
		return err
	}
	if _, ok := present["radio_effect"]; !ok {
		read.RadioEffect = DefaultRadioEffect
	}
	*v = EngineerSettings2(read)
	return nil
}

func (s EngineerSettings2) Validate() error {
	// mute_key se copia al estado: sin tope, este no cabría en su límite.
	if s.Version != 2 || s.Volume > 100 || s.RadioEffect > 100 || len(s.MuteKey) > 64 {
		return protocol("versión, volumen, efecto de radio o tecla de Engineer desconocidos")
	}
	switch s.Chatter {
	case "", "low", "normal", "high":
	default:
		return protocol("nivel de charla de Engineer desconocido")
	}
	return EngineerSettings{Version: 1, Locale: s.Locale}.Validate()
}

// V2 es lo que un v1 ya hacía, dicho en v2, pero apagado: el v1 nacía encendido y
// no dice si alguien lo quiso así. Encenderlo solo lo hace el v2.
func (s EngineerSettings) V2() EngineerSettings2 {
	v := EngineerSettings2{Version: 2, Locale: s.Locale, Families: s.Families,
		Spotter: true, Strategy: true, RadioEffect: DefaultRadioEffect}
	if s.Voice {
		v.Volume = 100
	}
	return v
}

// EngineerSettings2Path es el v2 junto al v1: engineer.json → engineer-2.json.
func EngineerSettings2Path(v1 string) string {
	extension := filepath.Ext(v1)
	return strings.TrimSuffix(v1, extension) + "-2" + extension
}

type EngineerMessage struct {
	Epoch    uint64 `json:"epoch" required:"true"`
	Sequence uint64 `json:"sequence" required:"true"`
	Intent   string `json:"intent" required:"true"`
	Locale   string `json:"locale" required:"true"`
	Text     string `json:"text" required:"true"`
}

func (v *EngineerMessage) UnmarshalJSON(data []byte) error { return strictJSON(data, v) }

type EngineerStatus struct {
	Version     uint8             `json:"version" required:"true"`
	Active      bool              `json:"active" required:"true"`
	PID         uint32            `json:"pid" required:"true"`
	Settings    EngineerSettings2 `json:"settings" required:"true"`
	Assets      map[string]bool   `json:"assets" required:"true"`
	LastMessage *EngineerMessage  `json:"last_message"`
	Error       *string           `json:"error"`
	Request     *EngineerAnswer   `json:"request"`
	Mute        EngineerMute      `json:"mute"`
}

// MuteKeyState es qué pasó con la tecla de callarlo.
type MuteKeyState string

const (
	MuteKeyNone       MuteKeyState = "none"
	MuteKeyWaiting    MuteKeyState = "waiting" // bien escrita; se coge al arrancar el juego
	MuteKeyRegistered MuteKeyState = "registered"
	MuteKeyInUse      MuteKeyState = "in_use"
	MuteKeyInvalid    MuteKeyState = "invalid"
	MuteKeyFailed     MuteKeyState = "failed"
)

// EngineerMute es si está callado y con qué tecla.
type EngineerMute struct {
	Muted bool         `json:"muted" required:"true"`
	Key   string       `json:"key" required:"true"`
	State MuteKeyState `json:"state" required:"true"`
}

// PreviewResult dice si sonó la última petición del buzón y, si no, por qué.
type PreviewResult string

const (
	PreviewPlayed   PreviewResult = "played"
	PreviewNoAccess PreviewResult = "no_access"
	PreviewDisabled PreviewResult = "disabled"
	PreviewNoVolume PreviewResult = "volume_zero"
	PreviewMuted    PreviewResult = "muted"
	PreviewBusy     PreviewResult = "busy" // está sonando un aviso de verdad
	PreviewOld      PreviewResult = "old"
	PreviewUnknown  PreviewResult = "unknown_intent"
	PreviewMissing  PreviewResult = "missing"
	PreviewFailed   PreviewResult = "failed"
)

// EngineerAnswer es la contestación a una petición del buzón.
type EngineerAnswer struct {
	ID     string        `json:"id" required:"true"`
	Result PreviewResult `json:"result" required:"true"`
}

type EngineerConnection string

const (
	EngineerConnectionWaiting      EngineerConnection = "waiting"
	EngineerConnectionLive         EngineerConnection = "live"
	EngineerConnectionStale        EngineerConnection = "stale"
	EngineerConnectionDisconnected EngineerConnection = "disconnected"
)

func (EngineerConnection) variants() []string {
	return []string{string(EngineerConnectionWaiting), string(EngineerConnectionLive), string(EngineerConnectionStale), string(EngineerConnectionDisconnected)}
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

func (Spotter) variants() []string {
	return []string{string(SpotterDisabled), string(SpotterWaitingSource), string(SpotterWaitingPlayer), string(SpotterWaitingPitLane), string(SpotterWaitingLowSpeed), string(SpotterUnavailableSpatial), string(SpotterReady)}
}

type VoiceEngine string

const (
	VoiceEngineCachedClipsWinmm VoiceEngine = "cached_clips_winmm"
	VoiceEngineUnavailable      VoiceEngine = "unavailable"
)

func (VoiceEngine) variants() []string {
	return []string{string(VoiceEngineCachedClipsWinmm), string(VoiceEngineUnavailable)}
}

type CachedVoice struct {
	Locale         string `json:"locale" required:"true"`
	Voice          string `json:"voice" required:"true"`
	ClipsAvailable bool   `json:"clips_available" required:"true"`
}

type VoiceStatus struct {
	Engine          VoiceEngine      `json:"engine" required:"true"`
	ClipsConfigured bool             `json:"clips_configured" required:"true"`
	SelectedVoice   string           `json:"selected_voice" required:"true"`
	CachedVoices    Vec[CachedVoice] `json:"cached_voices" required:"true"`
	Error           *string          `json:"error"`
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

func (AudioOutcome) variants() []string {
	return []string{string(AudioOutcomeDisabled), string(AudioOutcomeStarted), string(AudioOutcomeFinished), string(AudioOutcomeCancelled), string(AudioOutcomeMissing), string(AudioOutcomeUnavailable), string(AudioOutcomeFailed)}
}

type Delivery struct {
	ID           uint64          `json:"id" required:"true"`
	Message      EngineerMessage `json:"message" required:"true"`
	TextEmitted  bool            `json:"text_emitted" required:"true"`
	Audio        AudioOutcome    `json:"audio" required:"true"`
	SelectedAtMs uint64          `json:"selected_at_ms" required:"true"`
}

type DeliveryStatus struct {
	Pending        uint          `json:"pending" required:"true"`
	Speaking       bool          `json:"speaking" required:"true"`
	TextEnabled    bool          `json:"text_enabled" required:"true"`
	VoiceRequested bool          `json:"voice_requested" required:"true"`
	History        Vec[Delivery] `json:"history" required:"true"`
	Evicted        uint64        `json:"evicted" required:"true"`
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

func (v *EngineerRuntimeStatus) UnmarshalJSON(data []byte) error { return strictJSON(data, v) }
