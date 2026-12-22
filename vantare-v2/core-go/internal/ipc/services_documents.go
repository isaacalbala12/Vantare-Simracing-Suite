package ipc

import (
	"encoding/json"
)

type PilotProfile struct {
	PublicName   string                     `json:"public_name"`
	Description  string                     `json:"description"`
	Country      *string                    `json:"country"`
	Simulators   []string                   `json:"simulators"`
	FavoriteCar  string                     `json:"favorite_car"`
	FavoriteTeam string                     `json:"favorite_team"`
	Photo        *PilotPhoto                `json:"photo"`
	Extensions   map[string]json.RawMessage `json:"-"`
}

type PilotPhoto struct {
	Jpeg string `json:"jpeg" required:"true"`
}

func (v *PilotPhoto) UnmarshalJSON(data []byte) error {
	type wire PilotPhoto
	return decodeObject(data, (*wire)(v), true)
}

type PilotState struct {
	Profile        PilotProfile `json:"profile" required:"true"`
	Revision       uint64       `json:"revision" required:"true"`
	RemoteRevision uint64       `json:"remote_revision" required:"true"`
	Pending        bool         `json:"pending" required:"true"`
}

func (v *PilotState) UnmarshalJSON(data []byte) error {
	type wire PilotState
	return decodeObject(data, (*wire)(v), true)
}

type ReportV2 struct {
	ContractVersion string           `json:"contract_version" required:"true"`
	ReportID        string           `json:"report_id" required:"true"`
	Channel         string           `json:"channel" required:"true"`
	Title           string           `json:"title" required:"true"`
	Body            string           `json:"body" required:"true"`
	Consent         bool             `json:"consent" required:"true"`
	IdempotencyKey  string           `json:"idempotency_key" required:"true"`
	Variant         string           `json:"variant" required:"true"`
	Context         *json.RawMessage `json:"context,omitzero"`
	Attachments     *json.RawMessage `json:"attachments,omitzero"`
}

func (v *ReportV2) UnmarshalJSON(data []byte) error {
	type wire ReportV2
	return decodeObject(data, (*wire)(v), true)
}

type ReportFields struct {
	ActionText   string `json:"actionText" required:"true"`
	ExpectedText string `json:"expectedText" required:"true"`
	ObservedText string `json:"observedText" required:"true"`
	ContextText  string `json:"contextText" required:"true"`
	Module       string `json:"module" required:"true"`
}

func (v *ReportFields) UnmarshalJSON(data []byte) error {
	type wire ReportFields
	return decodeObject(data, (*wire)(v), true)
}

type ReportDraft struct {
	SchemaVersion  uint8               `json:"schemaVersion" required:"true"`
	IdempotencyKey string              `json:"idempotencyKey" required:"true"`
	Fields         ReportFields        `json:"fields" required:"true"`
	Screenshots    []ScreenshotPreview `json:"screenshots"`
}

func (v *ReportDraft) UnmarshalJSON(data []byte) error {
	type wire ReportDraft
	return decodeObject(data, (*wire)(v), true)
}

type ScreenshotPreview struct {
	ID       string `json:"id" required:"true"`
	Jpeg     string `json:"jpeg" required:"true"`
	Width    uint32 `json:"width" required:"true"`
	Height   uint32 `json:"height" required:"true"`
	ByteSize uint   `json:"byte_size" required:"true"`
}

func (v *ScreenshotPreview) UnmarshalJSON(data []byte) error {
	type wire ScreenshotPreview
	return decodeObject(data, (*wire)(v), true)
}

type ReportPreview struct {
	ID          string              `json:"id" required:"true"`
	Digest      string              `json:"digest" required:"true"`
	Payload     string              `json:"payload" required:"true"`
	AccountID   string              `json:"account_id" required:"true"`
	Channel     string              `json:"channel" required:"true"`
	Retry       bool                `json:"retry" required:"true"`
	Screenshots []ScreenshotPreview `json:"screenshots"`
}

func (v *ReportPreview) UnmarshalJSON(data []byte) error {
	type wire ReportPreview
	return decodeObject(data, (*wire)(v), true)
}

type ReportReceipt struct {
	ReportID    string `json:"report_id" required:"true"`
	ReportState string `json:"report_state" required:"true"`
	Idempotent  bool   `json:"idempotent" required:"true"`
	CreatedAt   string `json:"created_at" required:"true"`
}

func (v *ReportReceipt) UnmarshalJSON(data []byte) error {
	type wire ReportReceipt
	return decodeObject(data, (*wire)(v), true)
}

type RoadmapLocalized struct {
	Es string `json:"es" required:"true"`
	En string `json:"en" required:"true"`
	Pt string `json:"pt" required:"true"`
	It string `json:"it" required:"true"`
}

func (v *RoadmapLocalized) UnmarshalJSON(data []byte) error {
	type wire RoadmapLocalized
	return decodeObject(data, (*wire)(v), true)
}

type RoadmapItem struct {
	ID      string           `json:"id" required:"true"`
	Section string           `json:"section" required:"true"`
	Title   RoadmapLocalized `json:"title" required:"true"`
	Body    RoadmapLocalized `json:"body" required:"true"`
	Area    *string          `json:"area,omitzero"`
	Version *string          `json:"version,omitzero"`
	DueDate *string          `json:"dueDate,omitzero"`
}

func (v *RoadmapItem) UnmarshalJSON(data []byte) error {
	type wire RoadmapItem
	return decodeObject(data, (*wire)(v), true)
}

type RoadmapDocument struct {
	SchemaVersion uint32        `json:"schemaVersion" required:"true"`
	Items         []RoadmapItem `json:"items" required:"true"`
}

func (v *RoadmapDocument) UnmarshalJSON(data []byte) error {
	type wire RoadmapDocument
	return decodeObject(data, (*wire)(v), true)
}

type RoadmapPublication struct {
	ID          string          `json:"id" required:"true"`
	Document    RoadmapDocument `json:"document" required:"true"`
	PublishedAt string          `json:"published_at" required:"true"`
}

func (v *RoadmapPublication) UnmarshalJSON(data []byte) error {
	type wire RoadmapPublication
	return decodeObject(data, (*wire)(v), true)
}

type Participation struct {
	Questionnaires []Questionnaire `json:"questionnaires" required:"true"`
	Contributions  []Contribution  `json:"contributions" required:"true"`
}

func (v *Participation) UnmarshalJSON(data []byte) error {
	type wire Participation
	return decodeObject(data, (*wire)(v), true)
}

type Questionnaire struct {
	ID       string `json:"id" required:"true"`
	Version  string `json:"version" required:"true"`
	Title    string `json:"title" required:"true"`
	Question string `json:"question" required:"true"`
	Score    *uint8 `json:"score"`
	Note     string `json:"note" required:"true"`
}

func (v *Questionnaire) UnmarshalJSON(data []byte) error {
	type wire Questionnaire
	return decodeObject(data, (*wire)(v), true)
}

type Contribution struct {
	ID           string  `json:"id" required:"true"`
	Title        string  `json:"title" required:"true"`
	Body         string  `json:"body" required:"true"`
	State        string  `json:"state" required:"true"`
	Credit       bool    `json:"credit"`
	UpdatedAt    *string `json:"updated_at"`
	FixedVersion *string `json:"fixed_version"`
	Notice       bool    `json:"notice"`
}

func (v *Contribution) UnmarshalJSON(data []byte) error {
	type wire Contribution
	return decodeObject(data, (*wire)(v), true)
}

type TriageItem string

const (
	TriageItemSystem            TriageItem = "system"
	TriageItemSession           TriageItem = "session"
	TriageItemAppLog            TriageItem = "app_log"
	TriageItemTelemetryFragment TriageItem = "telemetry_fragment"
	TriageItemPosthogSession    TriageItem = "posthog_session"
)

func (v *TriageItem) UnmarshalJSON(data []byte) error {
	return decodeEnum(data, v, "", TriageItemSystem, TriageItemSession, TriageItemAppLog, TriageItemTelemetryFragment, TriageItemPosthogSession)
}

type TriageSelection struct {
	Items []TriageItem `json:"items" required:"true"`
}

func (v *TriageSelection) UnmarshalJSON(data []byte) error {
	type wire TriageSelection
	return decodeObject(data, (*wire)(v), true)
}

type TriageAttachment struct {
	Kind    string `json:"kind" required:"true"`
	Content string `json:"content" required:"true"`
	Sha256  string `json:"sha256" required:"true"`
}

func (v *TriageAttachment) UnmarshalJSON(data []byte) error {
	type wire TriageAttachment
	return decodeObject(data, (*wire)(v), true)
}

type TriagePacket struct {
	ID          string             `json:"id" required:"true"`
	Title       string             `json:"title" required:"true"`
	Body        string             `json:"body" required:"true"`
	Context     json.RawMessage    `json:"context" required:"true"`
	Attachments []TriageAttachment `json:"attachments" required:"true"`
}

func (v *TriagePacket) UnmarshalJSON(data []byte) error {
	type wire TriagePacket
	return decodeObject(data, (*wire)(v), true)
}

type TriagePreview struct {
	ID      string       `json:"id" required:"true"`
	Channel string       `json:"channel" required:"true"`
	Packet  TriagePacket `json:"packet" required:"true"`
}

func (v *TriagePreview) UnmarshalJSON(data []byte) error {
	type wire TriagePreview
	return decodeObject(data, (*wire)(v), true)
}
