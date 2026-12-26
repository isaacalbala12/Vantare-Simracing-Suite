// Package account es el estado de la pantalla de Cuenta. La autenticación es de
// los servicios y los derechos, solo de la política del núcleo.
package account

import (
	"encoding/json"
	"errors"

	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/hubhost/strict"
	"vantare/core/internal/ipc"
)

// Límites de la pantalla.
const (
	TextMax              = 300
	NameMax              = 128
	PhotoBase64Max       = 32 * 1024
	EmailMax             = 254
	PasswordMax          = 1024
	CodeLength           = 6
	RetryAfterMaxSeconds = 600
	PurchaseWaitSeconds  = 600
	LoginPollMs          = 250
	LicensePollMs        = 5000
	// WarnMs: aviso «caduca pronto».
	WarnMs = 24 * 60 * 60 * 1000
)

// Estados de la puerta de acceso.
const (
	gateNone           = "none"
	gateChecking       = "checking"
	gateChoose         = "choose"
	gateEmail          = "email"
	gateWaitingBrowser = "waitingBrowser"
	gateCanceling      = "canceling"
	gateLoggingOut     = "loggingOut"
	gateLogoutFailed   = "logoutFailed"
)

var sessionNames = map[ipc.AccountSession]string{
	ipc.AccountSessionSignedOut:   "signedOut",
	ipc.AccountSessionSignedIn:    "signedIn",
	ipc.AccountSessionNeedsSignIn: "needsSignIn",
	ipc.AccountSessionPending:     "pending",
}

var emailModes = map[string]ipc.EmailMode{
	"signInCode": ipc.EmailModeSignInCode, "signInPassword": ipc.EmailModeSignInPassword,
	"signUpCode": ipc.EmailModeSignUpCode, "signUpPassword": ipc.EmailModeSignUpPassword,
	"recovery": ipc.EmailModeRecovery,
}

var emailStages = map[ipc.EmailStage]string{
	ipc.EmailStageForm: "form", ipc.EmailStageCode: "code", ipc.EmailStageNewPassword: "newPassword",
	ipc.EmailStageConsent: "consent", ipc.EmailStageAuthorizing: "authorizing",
	ipc.EmailStageHostedRequired: "hostedRequired",
}

var products = map[string]ipc.BillingProduct{
	"proMonthly": ipc.BillingProductProMonthly, "proAnnual": ipc.BillingProductProAnnual,
	"founders": ipc.BillingProductFounders,
}

// PlanView: verified, unverified, founders o denied (con texto).
type PlanView struct {
	Kind string  `json:"kind"`
	Text *string `json:"text,omitempty"`
}

// LicenseView es lo que se cuenta de la licencia firmada; no concede nada.
type LicenseView struct {
	// Tester sale solo de Policy.Tester.
	Tester bool   `json:"tester"`
	Status string `json:"status"` // active, expiring, grace
	// UntilMs es nil sin caducidad.
	UntilMs *uint64 `json:"untilMs" strict:"required"`
}

// ModuleView es el estado de un módulo del producto.
type ModuleView struct {
	ID     string `json:"id"`
	Status string `json:"status"` // included, unverified, soon
}

// EmailView es el formulario de correo.
type EmailView struct {
	Mode              string `json:"mode"`
	Stage             string `json:"stage"`
	Restarted         bool   `json:"restarted"`
	RetryAfterSeconds uint16 `json:"retryAfterSeconds"`
	Message           string `json:"message"`
}

// CopyLinkView es el enlace manual de acceso.
type CopyLinkView struct {
	Available bool `json:"available"`
	Copied    bool `json:"copied"`
}

// PurchaseView es la espera de una compra.
type PurchaseView struct {
	Waiting bool    `json:"waiting"`
	Message *string `json:"message" strict:"required"`
}

// View es la pantalla de Cuenta.
type View struct {
	Configured           bool          `json:"configured"`
	Gate                 string        `json:"gate"`
	Session              string        `json:"session"`
	Working              bool          `json:"working"`
	Name                 string        `json:"name"`
	Photo                *string       `json:"photo" strict:"required"`
	Plan                 PlanView      `json:"plan"`
	License              *LicenseView  `json:"license" strict:"required"`
	Verified             bool          `json:"verified"`
	Blocked              bool          `json:"blocked"`
	Modules              [5]ModuleView `json:"modules"`
	Email                *EmailView    `json:"email" strict:"required"`
	CopyLink             CopyLinkView  `json:"copyLink"`
	Error                *string       `json:"error" strict:"required"`
	Notice               *string       `json:"notice" strict:"required"`
	SessionNotice        bool          `json:"sessionNotice"`
	CanReturnAfterLogout bool          `json:"canReturnAfterLogout"`
	DeviceLimit          bool          `json:"deviceLimit"`
	Purchase             PurchaseView  `json:"purchase"`
	Portal               bool          `json:"portal"`
	Channel              string        `json:"channel"`
	// Person es la huella opaca de la cuenta (module.CoreStatus.Person). Solo la
	// interfaz la usa, para saber de quién es lo que hay a medias; falta sin
	// sesión o mientras el núcleo se relanza.
	Person string `json:"person,omitempty" strict:"default"`
	// Cloud es la cuenta del servidor (native-account).
	Cloud CloudView `json:"cloud"`
	// DeviceResetAtMs: desde cuándo se puede volver a traer la cuenta aquí.
	DeviceResetAtMs *uint64 `json:"deviceResetAtMs" strict:"required"`
}

// Estados de CloudView.Status que no vienen de los servicios.
const (
	cloudUnknown = "unknown"
	cloudLoading = "loading"
)

// En qué quedó el último borrado pedido.
const (
	deletionIdle    = "idle"
	deletionWorking = "working"
)

// CloudAccount son los datos de la cuenta que pinta la pantalla.
type CloudAccount struct {
	Email    string        `json:"email"`
	Name     *string       `json:"name" strict:"required"`
	Google   bool          `json:"google"`
	Discord  bool          `json:"discord"`
	Password bool          `json:"password"`
	Plan     ipc.CloudPlan `json:"plan"`
}

// CloudView: unknown, loading, ready, notOffered, failed o incomplete.
type CloudView struct {
	Status   string        `json:"status"`
	Account  *CloudAccount `json:"account" strict:"required"`
	Deletion string        `json:"deletion"`
}

// ConfirmEmail es el correo escrito para eliminar la cuenta. Nunca se imprime.
type ConfirmEmail string

// String lo tapa en cualquier registro.
func (ConfirmEmail) String() string { return "ConfirmEmail([redacted])" }

// GoString, igual.
func (ConfirmEmail) GoString() string { return "ConfirmEmail([redacted])" }

// EmailIntent es una orden del formulario. Nunca se imprime: lleva credenciales.
type EmailIntent struct {
	Action, Mode, Email, Password, Code string
	SignOutOthers                       bool
}

// String oculta las credenciales en cualquier registro.
func (EmailIntent) String() string { return "EmailIntent([redacted])" }

// GoString, igual.
func (EmailIntent) GoString() string { return "EmailIntent([redacted])" }

type intentOnly struct {
	Action string `json:"action"`
}
type intentOpen struct {
	Action string `json:"action"`
	Mode   string `json:"mode"`
}
type intentBegin struct {
	Action   string `json:"action"`
	Mode     string `json:"mode"`
	Email    string `json:"email"`
	Password string `json:"password"`
}
type intentVerify struct {
	Action string `json:"action"`
	Code   string `json:"code"`
}
type intentReset struct {
	Action        string `json:"action"`
	Password      string `json:"password"`
	SignOutOthers bool   `json:"signOutOthers"`
}

var errIntent = errors.New("account: orden de correo desconocida")

func (i *EmailIntent) wire() any {
	switch i.Action {
	case "open":
		return &intentOpen{i.Action, i.Mode}
	case "begin":
		return &intentBegin{i.Action, i.Mode, i.Email, i.Password}
	case "verify":
		return &intentVerify{i.Action, i.Code}
	case "reset":
		return &intentReset{i.Action, i.Password, i.SignOutOthers}
	case "resend", "finish", "cancel":
		return &intentOnly{i.Action}
	}
	return nil
}

// MarshalJSON escribe solo los campos de su acción.
func (i EmailIntent) MarshalJSON() ([]byte, error) {
	wire := i.wire()
	if wire == nil {
		return nil, errIntent
	}
	return json.Marshal(wire)
}

// UnmarshalJSON rechaza campos ajenos a la acción.
func (i *EmailIntent) UnmarshalJSON(data []byte) error {
	var head intentOnly
	if err := json.Unmarshal(data, &head); err != nil {
		return errIntent
	}
	*i = EmailIntent{Action: head.Action}
	wire := i.wire()
	if wire == nil {
		return errIntent
	}
	if err := strict.Unmarshal(data, wire); err != nil {
		return errIntent // el texto del fallo podría repetir un valor
	}
	switch w := wire.(type) {
	case *intentOpen:
		i.Mode = w.Mode
	case *intentBegin:
		i.Mode, i.Email, i.Password = w.Mode, w.Email, w.Password
	case *intentVerify:
		i.Code = w.Code
	case *intentReset:
		i.Password, i.SignOutOthers = w.Password, w.SignOutOthers
	}
	if (i.Action == "open" || i.Action == "begin") && emailModes[i.Mode] == "" {
		return errIntent
	}
	return nil
}

var errInvalid = &module.Error{Kind: "accountInvalid"}
