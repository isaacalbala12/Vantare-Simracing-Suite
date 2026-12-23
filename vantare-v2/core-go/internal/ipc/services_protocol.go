package ipc

import "slices"

type ServicesCommand struct {
	Command                      string          `wire:"command"`
	Consent                      bool            `wire:"consent" required:"true"`
	Source                       MailSource      `wire:"source" required:"true"`
	Profile                      PilotProfile    `wire:"profile" required:"true"`
	ExpectedRevision             uint64          `wire:"expected_revision" required:"true"`
	Action                       EmailAction     `wire:"action" required:"true"`
	Product                      BillingProduct  `wire:"product" required:"true"`
	ID                           string          `wire:"id" required:"true"`
	Score                        uint8           `wire:"score" required:"true"`
	Note                         string          `wire:"note" required:"true"`
	Title                        string          `wire:"title" required:"true"`
	Body                         string          `wire:"body" required:"true"`
	UpdatedAt                    string          `wire:"updated_at" required:"true"`
	Selection                    TriageSelection `wire:"selection" required:"true"`
	PreviewID                    string          `wire:"preview_id" required:"true"`
	Fields                       ReportFields    `wire:"fields" required:"true"`
	DraftSaveExpectedRevision    *string         `wire:"expected_revision"`
	DraftDiscardExpectedRevision *string         `wire:"expected_revision"`
}

const (
	ServicesCommandMailConsentGet         = "MailConsentGet"
	ServicesCommandMailConsentSet         = "MailConsentSet"
	ServicesCommandPilotLoad              = "PilotLoad"
	ServicesCommandPilotSave              = "PilotSave"
	ServicesCommandPilotSync              = "PilotSync"
	ServicesCommandStatus                 = "Status"
	ServicesCommandAccountBegin           = "AccountBegin"
	ServicesCommandAccountCancel          = "AccountCancel"
	ServicesCommandAccountEmail           = "AccountEmail"
	ServicesCommandAccountPoll            = "AccountPoll"
	ServicesCommandAccountCopyLink        = "AccountCopyLink"
	ServicesCommandAccountRenew           = "AccountRenew"
	ServicesCommandAccountProfileRefresh  = "AccountProfileRefresh"
	ServicesCommandLogout                 = "Logout"
	ServicesCommandLicenseStatus          = "LicenseStatus"
	ServicesCommandLicenseRenew           = "LicenseRenew"
	ServicesCommandLicenseRenewAutomatic  = "LicenseRenewAutomatic"
	ServicesCommandProbe                  = "Probe"
	ServicesCommandPurchase               = "Purchase"
	ServicesCommandDeviceReset            = "DeviceReset"
	ServicesCommandCalendarRefresh        = "CalendarRefresh"
	ServicesCommandRoadmapCached          = "RoadmapCached"
	ServicesCommandRoadmapRefresh         = "RoadmapRefresh"
	ServicesCommandTestingRefresh         = "TestingRefresh"
	ServicesCommandTestingAnswer          = "TestingAnswer"
	ServicesCommandTestingContribute      = "TestingContribute"
	ServicesCommandTestingCredit          = "TestingCredit"
	ServicesCommandTestingNoticeRead      = "TestingNoticeRead"
	ServicesCommandTriagePrepare          = "TriagePrepare"
	ServicesCommandTriageSend             = "TriageSend"
	ServicesCommandDraftLoad              = "DraftLoad"
	ServicesCommandDraftSave              = "DraftSave"
	ServicesCommandDraftDiscard           = "DraftDiscard"
	ServicesCommandReportCapture          = "ReportCapture"
	ServicesCommandReportRemoveScreenshot = "ReportRemoveScreenshot"
	ServicesCommandReportPrepare          = "ReportPrepare"
	ServicesCommandReportRetryPrepare     = "ReportRetryPrepare"
	ServicesCommandReportSend             = "ReportSend"
	ServicesCommandShutdown               = "Shutdown"
)

var servicesCommandFields = map[string][]string{
	ServicesCommandMailConsentGet:         nil,
	ServicesCommandMailConsentSet:         {"Consent", "Source"},
	ServicesCommandPilotLoad:              nil,
	ServicesCommandPilotSave:              {"Profile", "ExpectedRevision"},
	ServicesCommandPilotSync:              nil,
	ServicesCommandStatus:                 nil,
	ServicesCommandAccountBegin:           nil,
	ServicesCommandAccountCancel:          nil,
	ServicesCommandAccountEmail:           {"Action"},
	ServicesCommandAccountPoll:            nil,
	ServicesCommandAccountCopyLink:        nil,
	ServicesCommandAccountRenew:           nil,
	ServicesCommandAccountProfileRefresh:  nil,
	ServicesCommandLogout:                 nil,
	ServicesCommandLicenseStatus:          nil,
	ServicesCommandLicenseRenew:           nil,
	ServicesCommandLicenseRenewAutomatic:  nil,
	ServicesCommandProbe:                  nil,
	ServicesCommandPurchase:               {"Product"},
	ServicesCommandDeviceReset:            nil,
	ServicesCommandCalendarRefresh:        nil,
	ServicesCommandRoadmapCached:          nil,
	ServicesCommandRoadmapRefresh:         nil,
	ServicesCommandTestingRefresh:         nil,
	ServicesCommandTestingAnswer:          {"ID", "Score", "Note"},
	ServicesCommandTestingContribute:      {"ID", "Title", "Body", "Consent"},
	ServicesCommandTestingCredit:          {"ID", "Consent"},
	ServicesCommandTestingNoticeRead:      {"ID", "UpdatedAt"},
	ServicesCommandTriagePrepare:          {"Title", "Body", "Selection", "Consent"},
	ServicesCommandTriageSend:             {"PreviewID"},
	ServicesCommandDraftLoad:              nil,
	ServicesCommandDraftSave:              {"Fields", "DraftSaveExpectedRevision"},
	ServicesCommandDraftDiscard:           {"DraftDiscardExpectedRevision"},
	ServicesCommandReportCapture:          {"Fields"},
	ServicesCommandReportRemoveScreenshot: {"ID", "Fields"},
	ServicesCommandReportPrepare:          nil,
	ServicesCommandReportRetryPrepare:     nil,
	ServicesCommandReportSend:             {"PreviewID"},
	ServicesCommandShutdown:               nil,
}

func (v ServicesCommand) MarshalJSON() ([]byte, error) {
	return marshalTagged(v, v.Command, servicesCommandFields)
}
func (v *ServicesCommand) UnmarshalJSON(data []byte) error {
	if err := unmarshalTagged(data, v, servicesCommandFields); err != nil {
		return err
	}
	// Selection es un BTreeSet: sin repetidos y en el orden de sus variantes.
	items := v.Selection.Items
	slices.SortFunc(items, func(a, b TriageItem) int { return slices.Index(triageItems, a) - slices.Index(triageItems, b) })
	v.Selection.Items = slices.Compact(items)
	return nil
}

type MailSource string

const (
	MailSourceOnboarding MailSource = "onboarding"
	MailSourceSettings   MailSource = "settings"
)

func (v *MailSource) UnmarshalJSON(data []byte) error {
	return decodeEnum(data, v, "", MailSourceOnboarding, MailSourceSettings)
}

type EmailAction struct {
	Action                 string    `wire:"action"`
	Mode                   EmailMode `wire:"mode" required:"true"`
	Email                  string    `wire:"email" required:"true"`
	Password               string    `wire:"password" required:"true"`
	Code                   string    `wire:"code" required:"true"`
	SignOutOfOtherSessions bool      `wire:"sign_out_of_other_sessions" required:"true"`
}

const (
	EmailActionBegin  = "Begin"
	EmailActionVerify = "Verify"
	EmailActionReset  = "Reset"
	EmailActionResend = "Resend"
	EmailActionFinish = "Finish"
	EmailActionCancel = "Cancel"
)

var emailActionFields = map[string][]string{
	EmailActionBegin:  {"Mode", "Email", "Password"},
	EmailActionVerify: {"Code"},
	EmailActionReset:  {"Password", "SignOutOfOtherSessions"},
	EmailActionResend: {},
	EmailActionFinish: {},
	EmailActionCancel: {},
}

func (v EmailAction) MarshalJSON() ([]byte, error) {
	return marshalTagged(v, v.Action, emailActionFields)
}
func (v *EmailAction) UnmarshalJSON(data []byte) error {
	return unmarshalTagged(data, v, emailActionFields)
}

type EmailMode string

const (
	EmailModeSignInCode     EmailMode = "sign_in_code"
	EmailModeSignInPassword EmailMode = "sign_in_password"
	EmailModeSignUpCode     EmailMode = "sign_up_code"
	EmailModeSignUpPassword EmailMode = "sign_up_password"
	EmailModeRecovery       EmailMode = "recovery"
)

func (v *EmailMode) UnmarshalJSON(data []byte) error {
	return decodeEnum(data, v, "", EmailModeSignInCode, EmailModeSignInPassword, EmailModeSignUpCode, EmailModeSignUpPassword, EmailModeRecovery)
}

type EmailStage string

const (
	EmailStageForm           EmailStage = "form"
	EmailStageCode           EmailStage = "code"
	EmailStageNewPassword    EmailStage = "new_password"
	EmailStageConsent        EmailStage = "consent"
	EmailStageAuthorizing    EmailStage = "authorizing"
	EmailStageHostedRequired EmailStage = "hosted_required"
)

func (v *EmailStage) UnmarshalJSON(data []byte) error {
	return decodeEnum(data, v, "", EmailStageForm, EmailStageCode, EmailStageNewPassword, EmailStageConsent, EmailStageAuthorizing, EmailStageHostedRequired)
}

type SupervisorHello struct {
	Version uint32 `json:"version" required:"true"`
	Nonce   string `json:"nonce" required:"true"`
}

func (v *SupervisorHello) UnmarshalJSON(data []byte) error {
	type wire SupervisorHello
	return decodeObject(data, (*wire)(v), true)
}

type ServicesRequest struct {
	Version  uint32          `json:"version" required:"true"`
	Sequence uint64          `json:"sequence" required:"true"`
	Nonce    string          `json:"nonce" required:"true"`
	Command  ServicesCommand `json:"command" required:"true"`
}

func (v *ServicesRequest) UnmarshalJSON(data []byte) error {
	type wire ServicesRequest
	return decodeObject(data, (*wire)(v), true)
}

type RenewalOutcome string

const (
	RenewalOutcomeVerified   RenewalOutcome = "Verified"
	RenewalOutcomeDefinitive RenewalOutcome = "Definitive"
	RenewalOutcomeTransient  RenewalOutcome = "Transient"
)

func (v *RenewalOutcome) UnmarshalJSON(data []byte) error {
	return decodeEnum(data, v, "", RenewalOutcomeVerified, RenewalOutcomeDefinitive, RenewalOutcomeTransient)
}

type LicenseNotice struct {
	Kind    string         `wire:"kind"`
	Outcome RenewalOutcome `wire:"outcome" required:"true"`
	Message string         `wire:"message" required:"true"`
}

const (
	LicenseNoticeFailure     = "Failure"
	LicenseNoticeDeviceLimit = "DeviceLimit"
)

var licenseNoticeFields = map[string][]string{
	LicenseNoticeFailure:     {"Outcome", "Message"},
	LicenseNoticeDeviceLimit: {"Message"},
}

func (v LicenseNotice) MarshalJSON() ([]byte, error) {
	return marshalTagged(v, v.Kind, licenseNoticeFields)
}
func (v *LicenseNotice) UnmarshalJSON(data []byte) error {
	return unmarshalTagged(data, v, licenseNoticeFields)
}

type ServicesReply struct {
	Result               string              `wire:"result"`
	Policy               Policy              `wire:"policy" required:"true"`
	Session              *AccountSession     `wire:"session"`
	Notice               *LicenseNotice      `wire:"notice"`
	Outcome              RenewalOutcome      `wire:"outcome" required:"true"`
	Message              string              `wire:"message" required:"true"`
	Consent              bool                `wire:"consent" required:"true"`
	Locale               *string             `wire:"locale"`
	Revision             uint64              `wire:"revision" required:"true"`
	State                PilotState          `wire:"state" required:"true"`
	URL                  string              `wire:"url" required:"true"`
	AccountConfigured    bool                `wire:"account_configured" required:"true"`
	Draft                *ReportDraft        `wire:"draft"`
	DraftRevision        *string             `wire:"revision"`
	Preview              ReportPreview       `wire:"preview" required:"true"`
	Receipt              ReportReceipt       `wire:"receipt" required:"true"`
	DraftState           DraftState          `wire:"draft_state" required:"true"`
	Schedule             *string             `wire:"schedule"`
	Fallback             *string             `wire:"fallback"`
	Data                 Participation       `wire:"data" required:"true"`
	TriagePreviewPreview TriagePreview       `wire:"preview" required:"true"`
	Publication          *RoadmapPublication `wire:"publication"`
	FetchedAt            *uint64             `wire:"fetched_at"`
	Stale                bool                `wire:"stale" required:"true"`
	Stage                EmailStage          `wire:"stage" required:"true"`
	RetryAfterSeconds    uint64              `wire:"retry_after_seconds" required:"true"`
	Error                *string             `wire:"error"`
	AccountLinkURL       LoginLink           `wire:"url" required:"true"`
	AccountSession       AccountSession      `wire:"session" required:"true"`
	CopyLink             bool                `wire:"copy_link"`
	SignedIn             bool                `wire:"signed_in" required:"true"`
	Profile              *AccountProfile     `wire:"profile"`
	ExpiresAt            *uint64             `wire:"expires_at"`
	Pending              bool                `wire:"pending" required:"true"`
}

const (
	ServicesReplyLicenseStatus  = "LicenseStatus"
	ServicesReplyLicenseFailure = "LicenseFailure"
	ServicesReplyMailConsent    = "MailConsent"
	ServicesReplyPilot          = "Pilot"
	ServicesReplyCheckout       = "Checkout"
	ServicesReplyLicense        = "License"
	ServicesReplyStatus         = "Status"
	ServicesReplyClosed         = "Closed"
	ServicesReplyDraftConflict  = "DraftConflict"
	ServicesReplyDraft          = "Draft"
	ServicesReplyReportPreview  = "ReportPreview"
	ServicesReplyReportReceipt  = "ReportReceipt"
	ServicesReplyCalendar       = "Calendar"
	ServicesReplyTesting        = "Testing"
	ServicesReplyTriagePreview  = "TriagePreview"
	ServicesReplyRoadmap        = "Roadmap"
	ServicesReplyEmail          = "Email"
	ServicesReplyAccountLink    = "AccountLink"
	ServicesReplyAccount        = "Account"
	ServicesReplyError          = "Error"
	ServicesReplyDeviceLimit    = "DeviceLimit"
)

var servicesReplyFields = map[string][]string{
	ServicesReplyLicenseStatus:  {"Policy", "Session", "Notice"},
	ServicesReplyLicenseFailure: {"Outcome", "Message"},
	ServicesReplyMailConsent:    {"Consent", "Locale", "Revision"},
	ServicesReplyPilot:          {"State", "Message"},
	ServicesReplyCheckout:       {"URL"},
	ServicesReplyLicense:        {"Policy", "Message"},
	ServicesReplyStatus:         {"AccountConfigured", "Message"},
	ServicesReplyClosed:         nil,
	ServicesReplyDraftConflict:  {"Draft", "Message"},
	ServicesReplyDraft:          {"DraftRevision", "Draft", "Message"},
	ServicesReplyReportPreview:  {"Preview"},
	ServicesReplyReportReceipt:  {"Receipt", "DraftState"},
	ServicesReplyCalendar:       {"Schedule", "Fallback"},
	ServicesReplyTesting:        {"Data"},
	ServicesReplyTriagePreview:  {"TriagePreviewPreview"},
	ServicesReplyRoadmap:        {"Publication", "FetchedAt", "Stale", "Message"},
	ServicesReplyEmail:          {"Stage", "RetryAfterSeconds", "Message", "Error"},
	ServicesReplyAccountLink:    {"AccountLinkURL"},
	ServicesReplyAccount:        {"AccountSession", "CopyLink", "SignedIn", "Profile", "ExpiresAt", "Pending", "Message", "Error"},
	ServicesReplyError:          {"Message"},
	ServicesReplyDeviceLimit:    {"Message"},
}

func (v ServicesReply) MarshalJSON() ([]byte, error) {
	return marshalTagged(v, v.Result, servicesReplyFields)
}
func (v *ServicesReply) UnmarshalJSON(data []byte) error {
	return unmarshalTagged(data, v, servicesReplyFields)
}

type AccountSession string

const (
	AccountSessionSignedOut   AccountSession = "SignedOut"
	AccountSessionSignedIn    AccountSession = "SignedIn"
	AccountSessionNeedsSignIn AccountSession = "NeedsSignIn"
	AccountSessionPending     AccountSession = "Pending"
)

func (v *AccountSession) UnmarshalJSON(data []byte) error {
	return decodeEnum(data, v, "", AccountSessionSignedOut, AccountSessionSignedIn, AccountSessionNeedsSignIn, AccountSessionPending)
}

type LoginLink string

type AccountProfile struct {
	Name      string  `json:"name" required:"true"`
	ImageURL  *string `json:"image_url"`
	ImageJpeg *string `json:"image_jpeg"`
}

func (v *AccountProfile) UnmarshalJSON(data []byte) error {
	type wire AccountProfile
	return decodeObject(data, (*wire)(v), true)
}

type BillingProduct string

const (
	BillingProductProMonthly     BillingProduct = "pro_monthly"
	BillingProductProAnnual      BillingProduct = "pro_annual"
	BillingProductLaunchLifetime BillingProduct = "launch_lifetime"
	BillingProductFounders       BillingProduct = "founders"
)

func (v *BillingProduct) UnmarshalJSON(data []byte) error {
	return decodeEnum(data, v, "", BillingProductProMonthly, BillingProductProAnnual, BillingProductLaunchLifetime, BillingProductFounders)
}

type DraftState string

const (
	DraftStateCleared        DraftState = "cleared"
	DraftStatePreserved      DraftState = "preserved"
	DraftStateCleanupPending DraftState = "cleanup_pending"
)

func (v *DraftState) UnmarshalJSON(data []byte) error {
	return decodeEnum(data, v, "", DraftStateCleared, DraftStatePreserved, DraftStateCleanupPending)
}

type ServicesResponse struct {
	Version  uint32        `json:"version" required:"true"`
	Sequence uint64        `json:"sequence" required:"true"`
	Reply    ServicesReply `json:"reply" required:"true"`
}

func (v *ServicesResponse) UnmarshalJSON(data []byte) error {
	type wire ServicesResponse
	return decodeObject(data, (*wire)(v), true)
}
