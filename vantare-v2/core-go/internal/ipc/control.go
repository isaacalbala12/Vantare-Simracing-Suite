package ipc

import "vantare/core/internal/jsonx"

type Policy struct {
	Version       uint32        `json:"version" required:"true"`
	Epoch         uint64        `json:"epoch" required:"true"`
	Revision      uint64        `json:"revision" required:"true"`
	CheckedAtMs   uint64        `json:"checked_at_ms" required:"true"`
	State         AccessState   `json:"state" required:"true"`
	SignedUntilMs *uint64       `json:"signed_until_ms"`
	GraceUntilMs  *uint64       `json:"grace_until_ms"`
	Catalog       CatalogAccess `json:"catalog" required:"true"`
	Engineer      bool          `json:"engineer" required:"true"`
	Strategy      bool          `json:"strategy" required:"true"`
	Analysis      bool          `json:"analysis" required:"true"`
	Calendar      bool          `json:"calendar" required:"true"`
	Tester        bool          `json:"tester"`
	Live          bool          `json:"live" required:"true"`
	Error         *string       `json:"error"`
}

func (v *Policy) UnmarshalJSON(data []byte) error { return strictJSON(data, v) }

type AccessState struct {
	Kind    string `wire:"kind"`
	UntilMs uint64 `wire:"until_ms" required:"true"`
}

const (
	AccessStateNoCredential     = "no_credential"
	AccessStateUnconfigured     = "unconfigured"
	AccessStateActive           = "active"
	AccessStateGrace            = "grace"
	AccessStateExpired          = "expired"
	AccessStateRecoveryRequired = "recovery_required"
	AccessStateClockBehind      = "clock_behind"
	AccessStateRevoked          = "revoked"
	AccessStateUnavailable      = "unavailable"
	AccessStateUpdateRequired   = "update_required"
)

var accessStateFields = map[string][]string{
	AccessStateNoCredential:     nil,
	AccessStateUnconfigured:     nil,
	AccessStateActive:           nil,
	AccessStateGrace:            nil,
	AccessStateExpired:          nil,
	AccessStateRecoveryRequired: nil,
	AccessStateClockBehind:      {"UntilMs"},
	AccessStateRevoked:          nil,
	AccessStateUnavailable:      nil,
	AccessStateUpdateRequired:   nil,
}

func (v AccessState) MarshalJSON() ([]byte, error) {
	return marshalTagged(v)
}
func (AccessState) variantFields() map[string][]string { return accessStateFields }
func (v *AccessState) UnmarshalJSON(data []byte) error { return strictJSON(data, v) }

type CatalogAccess string

func (v CatalogAccess) MarshalJSON() ([]byte, error) {
	if v == "" {
		v = CatalogAccessFree
	}
	return jsonx.Marshal(string(v))
}

const (
	CatalogAccessFree     CatalogAccess = "free"
	CatalogAccessLaunchV1 CatalogAccess = "launch_v1"
	CatalogAccessPro      CatalogAccess = "pro"
	CatalogAccessFounders CatalogAccess = "founders"
)

func (CatalogAccess) variants() []string {
	return []string{string(CatalogAccessFree), string(CatalogAccessLaunchV1), string(CatalogAccessPro), string(CatalogAccessFounders)}
}
func (v *CatalogAccess) UnmarshalJSON(data []byte) error { return strictJSON(data, v) }

type CoreLink struct {
	Pipe  string `json:"pipe" required:"true"`
	Image string `json:"image" required:"true"`
	Nonce string `json:"nonce" required:"true"`
}

func (v *CoreLink) UnmarshalJSON(data []byte) error { return strictJSON(data, v) }

type Bootstrap struct {
	Nonce string `json:"nonce" required:"true"`
}

func (v *Bootstrap) UnmarshalJSON(data []byte) error { return strictJSON(data, v) }

type ControlCommand struct {
	Command    string `wire:"command"`
	Credential string `wire:"credential" required:"true"`
	// Epoch y Since son la política que leyó quien renueva ANTES de pedir la
	// credencial al servidor: el núcleo ordena así renovación y revocación sin
	// mirar relojes. Cero, sin marca.
	Epoch uint64 `wire:"epoch"`
	Since uint64 `wire:"since"`
}

const (
	ControlCommandRead               = "Read"
	ControlCommandReadAccountSession = "ReadAccountSession"
	ControlCommandInstall            = "Install"
	ControlCommandInstallOnline      = "InstallOnline"
	ControlCommandInvalidate         = "Invalidate"
)

var controlCommandFields = map[string][]string{
	ControlCommandRead:               nil,
	ControlCommandReadAccountSession: {},
	ControlCommandInstall:            {"Credential"},
	ControlCommandInstallOnline:      {"Credential", "Epoch", "Since"},
	ControlCommandInvalidate:         nil,
}

func (v ControlCommand) MarshalJSON() ([]byte, error)     { return marshalTagged(v) }
func (ControlCommand) variantFields() map[string][]string { return controlCommandFields }
func (v *ControlCommand) UnmarshalJSON(data []byte) error { return strictJSON(data, v) }

type ControlRequest struct {
	Version  uint32         `json:"version" required:"true"`
	Sequence uint64         `json:"sequence" required:"true"`
	Nonce    string         `json:"nonce" required:"true"`
	Command  ControlCommand `json:"command" required:"true"`
}

func (v *ControlRequest) UnmarshalJSON(data []byte) error { return strictJSON(data, v) }

type ControlResponse struct {
	Version  uint32  `json:"version" required:"true"`
	Sequence uint64  `json:"sequence" required:"true"`
	Policy   Policy  `json:"policy" required:"true"`
	Error    *string `json:"error"`
}

func (v *ControlResponse) UnmarshalJSON(data []byte) error { return strictJSON(data, v) }
