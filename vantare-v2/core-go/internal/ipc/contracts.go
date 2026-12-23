package ipc

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"
)

const (
	DTOVersion         = 11
	ControlVersion     = 7
	ServicesVersion    = 21
	LauncherVersion    = 2
	LayoutVersion      = 1
	LayoutReadVersion  = 2 // lectura preparada; aún no se escribe
	LayoutMaxBytes     = 1 << 20
	EngineerMaxBytes   = 64 << 10
	MaxStatusBytes     = 128 << 10
	MaxFrame           = 128 << 10
	MaxTriageFrame     = 4 << 20
	StatusVersion      = 2
	HistoryLimit       = 64
	HeartbeatTimeoutMS = 3000
	MaxPhotoBytes      = 24 << 10
	MaxDocumentBytes   = 48 << 10
	IDLimit            = 256
	EventLimit         = 32
	StepLimit          = 128
	ProfileLimit       = 128
	SessionAlertsFile  = "session-alerts-feed.json"
)

const VersionErrorMessage = "versiones IPC incompatibles: reinicia núcleo, Hub y overlays de la misma build"

type VersionMismatch struct{}

func (VersionMismatch) Error() string { return VersionErrorMessage }

const (
	Rejected          = "rights-rejected"
	Unavailable       = "rights-operation-unavailable"
	InvalidCredential = "rights-credential-invalid"
)

func (s AccessState) PermitsAccess() bool {
	return s.Kind == AccessStateActive || s.Kind == AccessStateGrace
}
func (s AccessState) RequiresAttention() bool {
	return !s.PermitsAccess() && s.Kind != "" && s.Kind != AccessStateNoCredential
}
func (s AccessState) NeedsRecovery() bool {
	return s.Kind == AccessStateRecoveryRequired || s.Kind == AccessStateClockBehind
}
func (s AccessState) Message() string {
	switch s.Kind {
	case AccessStateUnconfigured:
		return "Servicio de derechos no configurado"
	case AccessStateExpired:
		return "La credencial ha caducado; comprueba el acceso."
	case AccessStateRecoveryRequired:
		return "Necesitas conexión para recuperar el acceso; comprueba el acceso o inicia sesión."
	case AccessStateClockBehind:
		return "El reloj está detrás de la frontera de seguridad guardada. Comprueba la fecha del equipo; puede ser necesario esperar antes de recuperar el acceso."
	case AccessStateRevoked:
		return "Acceso bloqueado"
	case AccessStateUnavailable:
		return "No se pudo verificar la política de acceso"
	case AccessStateUpdateRequired:
		return VersionErrorMessage
	}
	return ""
}
func (c CatalogAccess) AllowsWidget(id string) bool {
	if c == CatalogAccessPro || c == CatalogAccessFounders {
		return true
	}
	return id == "standings" || id == "relative" || id == "delta" || id == "pedals"
}
func (c CatalogAccess) AllowsModule(key string) bool {
	return c != CatalogAccessLaunchV1 || key == "vantare.module.calendar"
}
func Denied(s AccessState) Policy {
	return Policy{Version: ControlVersion, State: s, Catalog: CatalogAccessFree}
}
func (p Policy) EffectiveUntilMS() *uint64 {
	if p.GraceUntilMs != nil {
		return p.GraceUntilMs
	}
	return p.SignedUntilMs
}
func (p Policy) FreshAt(now uint64) bool {
	return p.Version == ControlVersion && p.Revision > 0 && now >= p.CheckedAtMs && now-p.CheckedAtMs < 2000
}
func (p Policy) CurrentAt(now uint64) bool {
	if !p.FreshAt(now) {
		return false
	}
	switch p.State.Kind {
	case AccessStateUnconfigured, AccessStateRevoked, AccessStateUnavailable, AccessStateUpdateRequired:
		return false
	}
	end := p.EffectiveUntilMS()
	return end == nil || now < *end
}
func (p Policy) ObservableAt(now uint64) bool {
	return p.FreshAt(now) && (!p.State.PermitsAccess() || p.CurrentAt(now))
}
func (p Policy) PermitsLaunch(now uint64) bool {
	return p.Epoch > 0 && p.CurrentAt(now) && p.State.PermitsAccess() && !p.Live
}
func (p Policy) Current() bool     { now, err := WallMS(); return err == nil && p.CurrentAt(now) }
func PipeName(photo string) string { return photo + "-rights" }
func WallMS() (uint64, error) {
	now := time.Now().UnixMilli()
	if now < 0 {
		return 0, errors.New("reloj de derechos inválido")
	}
	return uint64(now), nil
}
func NowMS() uint64 { now, _ := WallMS(); return now }

func (r AccountControlResponse) Validate(now uint64) (*AccountObservation, error) {
	if r.Version != ControlVersion {
		return nil, VersionMismatch{}
	}
	if r.Sequence != 1 || (r.Observation != nil && !r.Observation.Policy.ObservableAt(now)) {
		return nil, protocol("observación de cuenta inválida")
	}
	return r.Observation, nil
}
func lowerHex(value string, length int) bool {
	if len(value) != length {
		return false
	}
	for _, b := range []byte(value) {
		if !('0' <= b && b <= '9' || 'a' <= b && b <= 'f') {
			return false
		}
	}
	return true
}
func (a *AccountGeneration) UnmarshalJSON(data []byte) error {
	var value string
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	if !lowerHex(value, 64) {
		return errors.New("invalid account generation")
	}
	*a = AccountGeneration(value)
	return nil
}
func (AccountGeneration) String() string   { return "AccountGeneration([redacted])" }
func (AccountGeneration) GoString() string { return "AccountGeneration([redacted])" }
func (LoginLink) String() string           { return "LoginLink([redacted])" }
func (LoginLink) GoString() string         { return "LoginLink([redacted])" }
func (EmailAction) String() string         { return "EmailAction([redacted])" }
func (EmailAction) GoString() string       { return "EmailAction([redacted])" }

func validLauncherField(name, value string) bool {
	switch name {
	case "profile":
		return len(value) > 0 && len(value) <= IDLimit && !strings.ContainsRune(value, 0)
	case "revision":
		return lowerHex(value, 64)
	case "decision":
		u, err := strconv.ParseUint(value, 10, 64)
		return err == nil && u > 0 && strconv.FormatUint(u, 10) == value
	}
	return false
}

func (r *RequestID) UnmarshalJSON(data []byte) error {
	var value string
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	if !lowerHex(value, 32) {
		return errors.New("invalid launch request")
	}
	*r = RequestID(value)
	return nil
}
func (r *ResidentInstance) UnmarshalJSON(data []byte) error {
	var value string
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	if !lowerHex(value, 64) {
		return errors.New("invalid resident instance")
	}
	*r = ResidentInstance(value)
	return nil
}
func (r RunID) MarshalJSON() ([]byte, error) {
	return strconv.AppendQuote(nil, strconv.FormatUint(uint64(r), 10)), nil
}
func (r *RunID) UnmarshalJSON(data []byte) error {
	var value string
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	id, err := strconv.ParseUint(value, 10, 64)
	if err != nil || id == 0 || strconv.FormatUint(id, 10) != value {
		return protocol("invalid run id")
	}
	*r = RunID(id)
	return nil
}

func LauncherStatusPath(settings string) string {
	return replaceExtension(settings, "resident-status.json")
}
func LauncherRequestPath(settings string) string {
	return replaceExtension(settings, "resident-request.json")
}
func PermitsReviewedTrust(policy Policy, now uint64) bool { return policy.PermitsLaunch(now) }
func PermitsAnswer(policy Policy, action LauncherAction, now uint64) bool {
	if policy.Epoch == 0 {
		return false
	}
	switch action {
	case LauncherActionCancel, LauncherActionStop, LauncherActionLeave, LauncherActionCloseStarted:
		return policy.ObservableAt(now)
	case LauncherActionReuse, LauncherActionRestart, LauncherActionContinue:
		return policy.PermitsLaunch(now)
	}
	return false
}

func (s EngineerSettings) Validate() error {
	if s.Version != 1 || s.Locale != "es" && s.Locale != "en" && s.Locale != "it" && s.Locale != "pt-BR" {
		return protocol("versión/locale de Engineer desconocido")
	}
	return nil
}
func DefaultEngineerSettings() EngineerSettings {
	return EngineerSettings{Version: 1, Enabled: true, Locale: "es", Families: EngineerFamilies{Fuel: true, Flags: true, Pitstops: true, Laps: true}}
}
