package account

import (
	"time"

	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/ipc"
	"vantare/core/internal/services"
)

type operation int

const (
	opBegin operation = iota + 1
	opCancel
	opCopy
	opEmail
	opLogout
	opCheck
	opProfile
	opPurchase
	opReset
	opStatus
	opPoll
	opLicenseStatus
	opCloud
	opDelete
	opBilling
)

var opCommands = map[operation]string{
	opBegin: ipc.ServicesCommandAccountBegin, opCancel: ipc.ServicesCommandAccountCancel,
	opCopy: ipc.ServicesCommandAccountCopyLink, opLogout: ipc.ServicesCommandLogout,
	opCheck: ipc.ServicesCommandLicenseRenew, opProfile: ipc.ServicesCommandAccountProfileRefresh,
	opReset: ipc.ServicesCommandDeviceReset, opStatus: ipc.ServicesCommandStatus,
	opPoll: ipc.ServicesCommandAccountPoll, opLicenseStatus: ipc.ServicesCommandLicenseStatus,
	opCloud: ipc.ServicesCommandCloudAccount, opDelete: ipc.ServicesCommandCloudAccountDelete,
	opBilling: ipc.ServicesCommandBillingPortal,
}

type request struct {
	op         operation
	background bool
}

type state struct {
	reducer          reducer
	form             *form
	pending          map[operation]bool
	background       operation // 0: ninguno
	statusDone       bool
	needPoll         bool
	profileRequested bool
	due              time.Time
	name             string
	photo            *string
	notice           *string
	deviceLimit      bool
	purchaseUntil    time.Time
	purchaseMessage  *string
	logoutUncertain  bool
	browserAfter     time.Time
	abandoned        map[request]bool
	emailRetryAt     time.Time
	cloud            CloudView
	cloudWanted      bool
	deviceResetAt    *uint64
}

func newState() *state {
	return &state{reducer: newReducer(), pending: map[operation]bool{}, abandoned: map[request]bool{}, cloud: noCloud()}
}

func channel() string {
	if services.Channel == "" {
		return "development"
	}
	return services.Channel
}

func (s *state) signedIn() bool  { return s.reducer.session.identity == ipc.AccountSessionSignedIn }
func (s *state) canceling() bool { return s.reducer.transition == cancel }
func (s *state) loggingOut() bool {
	return s.reducer.transition == logout || s.pending[opLogout]
}
func (s *state) canCopy() bool {
	return s.reducer.linkAvailable && s.reducer.loginRequested && !s.canceling() && !s.loggingOut()
}

func (s *state) view(access module.AccessView, now time.Time, wall uint64) View {
	r := &s.reducer
	verified := access.Verified && !access.Blocked
	var email *form
	if !s.signedIn() {
		email = s.form
	}
	gate := gateChoose
	switch {
	case email != nil:
		gate = gateEmail
	case !r.required():
		gate = gateNone
	case r.transition == cancel:
		gate = gateCanceling
	case r.logoutFailed():
		gate = gateLogoutFailed
	case r.transition == logout:
		gate = gateLoggingOut
	case r.transition == choose:
	case r.loginRequested:
		gate = gateWaitingBrowser
	case !r.sessionChecked && r.err == nil:
		gate = gateChecking
	}
	plan := PlanView{Kind: "unverified"}
	switch {
	case verified && r.policy != nil && r.policy.Catalog == ipc.CatalogAccessLaunchV1:
		plan.Kind = "founders"
	case verified:
		plan.Kind = "verified"
	case access.Blocked:
		if text, denied := r.policyDenial(wall); denied {
			text = Clean(text)
			plan = PlanView{"denied", &text}
		}
	}
	status := func(included bool) string {
		if included {
			return "included"
		}
		return "unverified"
	}
	right := func(open bool) string {
		if verified && open {
			return "included"
		}
		return "soon"
	}
	out := View{
		Configured: r.configured, Gate: gate, Session: sessionNames[r.session.current()],
		Working: len(s.pending) > 0, Name: s.name, Photo: s.photo, Plan: plan,
		License:  licenseView(access, r.session.current(), r.policy, wall),
		Verified: verified, Blocked: access.Blocked,
		Modules: [5]ModuleView{
			{"studio", status(verified)}, {"launcher", status(verified)},
			{"calendar", status(verified && access.Calendar)}, {"strategy", right(access.Strategy)}, {"engineer", right(access.Engineer)},
		},
		CopyLink:             CopyLinkView{Available: s.canCopy() && clipboardConfigured()},
		Notice:               s.notice,
		SessionNotice:        r.session.current() == ipc.AccountSessionNeedsSignIn,
		CanReturnAfterLogout: verified && r.canReturnAfterLogout(wall),
		DeviceLimit:          s.deviceLimit,
		Purchase:             PurchaseView{now.Before(s.purchaseUntil), s.purchaseMessage},
		Portal:               portal() != "",
		Channel:              channel(),
		Cloud:                s.cloud,
		DeviceResetAtMs:      s.deviceResetAt,
	}
	out.CopyLink.Copied = out.CopyLink.Available && r.linkCopied
	if email != nil {
		out.Email = email.view(now)
	}
	if r.err != nil {
		text := Clean(*r.err)
		out.Error = &text
	}
	return out
}

func (s *state) observePolicy(policy ipc.Policy, now time.Time) {
	s.reducer.observeCorePolicy(policy)
	if !s.purchaseUntil.IsZero() && !now.Before(s.purchaseUntil) {
		s.stopPurchase("No se han confirmado los derechos. Usa Comprobar acceso para reintentarlo.")
	}
}

func (s *state) nextBackground(now time.Time) operation {
	switch r := &s.reducer; {
	case s.background != 0:
		return 0
	// La pantalla de Cuenta espera: no aguanta al siguiente sondeo de licencia.
	case s.cloudWanted && s.signedIn() && len(s.pending) == 0:
		return opCloud
	case now.Before(s.due):
		return 0
	case !s.statusDone:
		return opStatus
	case s.needPoll || r.session.pending && r.session.waiting:
		return opPoll
	case r.sessionKnown() && !s.profileRequested && s.name == "":
		return opProfile
	case r.sessionKnown():
		return opLicenseStatus
	}
	return 0
}

func (s *state) backgroundAccepted(op operation, now time.Time) {
	s.background = op
	if op == opProfile {
		s.profileRequested = true
	}
	if op == opCloud {
		s.cloudWanted = false
	}
	interval := LicensePollMs * time.Millisecond
	if op == opPoll {
		interval = LoginPollMs * time.Millisecond
	}
	s.due = now.Add(interval)
}

func (s *state) canStart(op operation) error {
	switch {
	case !s.reducer.configured:
		return module.ErrDenied
	case s.pending[op]:
		return module.ErrBusy
	case op == opLogout || op == opCancel:
		return nil
	case len(s.pending) > 0 || s.canceling() || s.loggingOut():
		return module.ErrBusy
	case op == opCopy && !s.canCopy():
		return module.ErrDenied
	case (op == opPurchase || op == opProfile || op == opReset || op == opDelete || op == opBilling) && !s.signedIn():
		return module.ErrDenied
	}
	return nil
}

func (s *state) accepted(op operation, o observation) {
	if op == opCancel || op == opLogout {
		for old := range s.pending {
			s.abandoned[request{old, false}] = true
		}
	}
	if (op == opBegin || op == opCancel || op == opLogout) && s.background != 0 {
		s.abandoned[request{s.background, true}] = true
	}
	s.reducer.requested(o)
	s.pending[op] = true
	s.notice = nil
	if op == opDelete {
		s.cloud.Deletion = deletionWorking
	}
	if op == opBegin || op == opLogout {
		s.name, s.photo, s.form = "", nil, nil
		s.profileRequested, s.logoutUncertain = false, false
		s.purchaseUntil = time.Time{}
		s.forgetCloud()
	}
	if op == opCancel {
		s.form = nil
	}
}

func (s *state) openEmail(mode string, now time.Time) error {
	if err := s.canStart(opEmail); err != nil {
		return err
	}
	if s.signedIn() {
		return module.ErrDenied
	}
	retry := now
	if s.emailRetryAt.After(now) {
		retry = s.emailRetryAt
	}
	s.form = &form{mode: mode, stage: "form", retryAt: retry}
	return nil
}

func (s *state) emailCommand(i EmailIntent, now time.Time) (ipc.ServicesCommand, error) {
	var command ipc.ServicesCommand
	if s.signedIn() {
		return command, module.ErrDenied
	}
	if err := s.canStart(opEmail); err != nil {
		return command, err
	}
	if s.form == nil {
		return command, errInvalid
	}
	action, err := s.form.command(i, now)
	if err != nil {
		return command, err
	}
	return ipc.ServicesCommand{Command: ipc.ServicesCommandAccountEmail, Action: action}, nil
}

func (s *state) choose() error {
	if err := s.canStart(opBegin); err != nil {
		return err
	}
	s.reducer.transition, s.reducer.err = choose, nil
	return nil
}

func (s *state) back(access module.AccessView) error {
	if len(s.pending) > 0 {
		return module.ErrBusy
	}
	r := &s.reducer
	if r.transition == choose || r.logoutFailed() && access.Verified && !access.Blocked {
		r.transition, r.err, s.logoutUncertain = idle, nil, false
		return nil
	}
	return module.ErrDenied
}

func (s *state) retryOperation() operation {
	switch {
	case s.reducer.transition == logout:
		return opLogout
	case s.reducer.sessionChecked:
		return opBegin
	}
	return opStatus
}

func (s *state) browserAvailable(now time.Time, purchase bool) error {
	if now.Before(s.browserAfter) || purchase && now.Before(s.purchaseUntil) {
		return module.ErrBusy
	}
	return nil
}

func (s *state) reserveBrowser(now time.Time, purchase bool) error {
	if err := s.browserAvailable(now, purchase); err != nil {
		return err
	}
	s.browserAfter = now.Add(5 * time.Second)
	return nil
}

func (s *state) stopPurchase(message string) {
	s.purchaseUntil, s.purchaseMessage = time.Time{}, &message
}

func (s *state) checkoutOpened(now time.Time) {
	s.purchaseUntil = now.Add(PurchaseWaitSeconds * time.Second)
	message := "Compra abierta. Los derechos se comprobarán automáticamente."
	s.purchaseMessage = &message
}

func (s *state) failed(op operation, cause error, background bool, now time.Time) {
	current := s.acceptsCompletion(op, background)
	s.retire(op, background)
	if current && s.cloudFailed(op) {
		return
	}
	if !current || background && (cause == error(module.ErrBusy) || cause == error(module.ErrDenied)) {
		return
	}
	message := "No se pudo completar el acceso. Inténtalo de nuevo."
	if cause == error(module.ErrBusy) {
		message = "Inténtalo de nuevo."
	} else if op == opLogout {
		message = "El cierre de sesión no se ha confirmado. Comprobando la sesión real."
	}
	s.reducer.reduce(&ipc.ServicesReply{Result: ipc.ServicesReplyError, Message: message}, true, false)
	if op == opLogout {
		s.logoutUncertain, s.needPoll, s.due = true, true, now
	}
}

func (s *state) acceptsCompletion(op operation, background bool) bool {
	switch {
	case s.abandoned[request{op, background}]:
		return false
	case s.pending[opLogout]:
		return op == opLogout
	}
	return !s.pending[opCancel] || op == opCancel
}

func (s *state) retire(op operation, background bool) {
	delete(s.abandoned, request{op, background})
	if background {
		s.background = 0
	} else {
		delete(s.pending, op)
	}
}

func expected(op operation, result string) bool {
	switch result {
	case ipc.ServicesReplyError:
		return true
	case ipc.ServicesReplyStatus:
		return op == opStatus || op == opCheck
	case ipc.ServicesReplyAccount:
		return op == opBegin || op == opCancel || op == opLogout || op == opPoll || op == opProfile || op == opReset || op == opEmail
	case ipc.ServicesReplyEmail:
		return op == opEmail || op == opPoll
	case ipc.ServicesReplyAccountLink:
		return op == opCopy
	case ipc.ServicesReplyCheckout:
		return op == opPurchase
	case ipc.ServicesReplyLicense, ipc.ServicesReplyLicenseFailure, ipc.ServicesReplyDeviceLimit:
		return op == opCheck || op == opReset
	case ipc.ServicesReplyDeviceCooldown:
		return op == opReset
	case ipc.ServicesReplyCloudAccount:
		return op == opCloud || op == opDelete
	case ipc.ServicesReplyBillingPortal:
		return op == opBilling
	case ipc.ServicesReplyLicenseStatus:
		return op == opLicenseStatus
	case ipc.ServicesReplyClosed:
		return op == opEmail
	}
	return false
}

func sanitize(r ipc.ServicesReply) ipc.ServicesReply {
	switch r.Result {
	case ipc.ServicesReplyStatus, ipc.ServicesReplyLicense, ipc.ServicesReplyLicenseFailure,
		ipc.ServicesReplyError, ipc.ServicesReplyDeviceLimit, ipc.ServicesReplyAccount, ipc.ServicesReplyEmail:
		r.Message = Clean(r.Message)
	}
	if r.Error != nil {
		text := Clean(*r.Error)
		r.Error = &text
	}
	if r.Profile != nil {
		r.Profile = &ipc.AccountProfile{Name: SafeName(r.Profile.Name), ImageJpeg: r.Profile.ImageJpeg}
	}
	return r
}

func nonEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func (s *state) observeAccount(reply *ipc.ServicesReply, op operation) {
	session := reply.AccountSession
	s.needPoll = session == ipc.AccountSessionPending
	if session == ipc.AccountSessionSignedIn || session == ipc.AccountSessionSignedOut && op == opLogout {
		s.form, s.emailRetryAt = nil, time.Time{}
	}
	if session == ipc.AccountSessionSignedOut {
		s.name, s.photo, s.logoutUncertain = "", nil, false
		s.forgetCloud()
	}
	known := session == ipc.AccountSessionSignedIn || session == ipc.AccountSessionNeedsSignIn
	if known && reply.Profile != nil {
		s.name, s.photo = SafeName(reply.Profile.Name), photo(reply.Profile.ImageJpeg)
	}
	s.notice = nonEmpty(reply.Message)
}

// complete aplica una respuesta de servicios.
func (s *state) complete(op operation, raw ipc.ServicesReply, background bool, now time.Time) error {
	if !s.acceptsCompletion(op, background) {
		s.retire(op, background)
		return module.ErrDenied
	}
	unconfirmed := op == opLogout && raw.Result == ipc.ServicesReplyAccount && raw.Error == nil &&
		raw.AccountSession != ipc.AccountSessionSignedOut
	if !expected(op, raw.Result) || unconfirmed {
		s.failed(op, module.ErrDenied, background, now)
		return module.ErrDenied
	}
	s.retire(op, background)
	if op == opCloud || op == opDelete || op == opBilling {
		s.completeCloud(op, raw)
		return nil
	}
	if s.logoutUncertain && background && op == opPoll && raw.Result == ipc.ServicesReplyAccount &&
		(raw.AccountSession == ipc.AccountSessionSignedIn || raw.AccountSession == ipc.AccountSessionNeedsSignIn) {
		s.reducer.session.observe(raw.AccountSession, false)
		s.reducer.sessionChecked, s.needPoll = true, false
		return nil
	}
	reply := sanitize(raw)
	accepted := s.reducer.reduce(&reply, true, op == opProfile)
	switch reply.Result {
	case ipc.ServicesReplyStatus:
		s.statusDone, s.needPoll = true, s.reducer.configured
		s.notice = nonEmpty(reply.Message)
	case ipc.ServicesReplyAccount:
		if accepted {
			s.observeAccount(&reply, op)
		}
	case ipc.ServicesReplyEmail:
		if s.form != nil {
			s.form.accept(emailStages[reply.Stage], reply.RetryAfterSeconds, reply.Message, reply.Error != nil, now)
			s.emailRetryAt = s.form.retryAt
		}
		s.needPoll = reply.Stage == ipc.EmailStageAuthorizing
	case ipc.ServicesReplyDeviceCooldown:
		s.deviceResetAt = reply.ExpiresAt
		s.reducer.transition = idle
	case ipc.ServicesReplyLicense:
		s.deviceLimit, s.deviceResetAt = false, nil
		s.needPoll = s.reducer.renewalAcknowledged(&reply)
		s.notice = nonEmpty(reply.Message)
	case ipc.ServicesReplyDeviceLimit:
		s.deviceLimit, s.notice = true, &reply.Message
	case ipc.ServicesReplyLicenseFailure, ipc.ServicesReplyError:
		s.notice = &reply.Message
		s.needPoll = reply.Result == ipc.ServicesReplyLicenseFailure
	}
	if s.reducer.nextPoll(&reply) {
		s.needPoll = true
	}
	s.reducer.session.waiting = false
	if s.signedIn() {
		s.form, s.emailRetryAt = nil, time.Time{}
	}
	if s.needPoll {
		s.due = now.Add(LoginPollMs * time.Millisecond)
	}
	return nil
}
