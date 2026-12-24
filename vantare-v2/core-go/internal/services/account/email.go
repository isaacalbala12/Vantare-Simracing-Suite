package account

// FAPI nativa y efímera. La única sesión duradera sigue siendo la OAuth v1.

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"

	"vantare/core/internal/ipc"
	"vantare/core/internal/services"
)

const (
	deviceGrant = "urn:ietf:params:oauth:grant-type:device_code"
	cooldown    = 30
)

type login struct {
	client         services.Secret
	mode           ipc.EmailMode
	id, emailID    string
	stage          ipc.EmailStage
	subject        string
	session        string
	sentAt         *uint64
	expiresAt      uint64
	blockedUntil   uint64
	deviceEndpoint *url.URL
	interval       uint64
	pending        *pending
}

type pending struct {
	exchange                 *Exchange
	deadline, next, interval uint64
}

// id cierra el alfabeto de lo remoto que acaba en una ruta.
func id(value string) (string, error) {
	if value == "" || len(value) > 256 || strings.ContainsFunc(value, func(r rune) bool {
		return !(r == '_' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z')
	}) {
		return "", services.ErrProtocol
	}
	return value, nil
}

// at recorre un JSON genérico como Value::pointer.
func at(value any, path ...string) any {
	for _, key := range path {
		switch node := value.(type) {
		case map[string]any:
			value = node[key]
		case []any:
			i, err := strconv.Atoi(key)
			if err != nil || i < 0 || i >= len(node) {
				return nil
			}
			value = node[i]
		default:
			return nil
		}
	}
	return value
}

func text(value any, path ...string) (string, bool) {
	s, ok := at(value, path...).(string)
	return s, ok
}

func password(value string) error {
	if value == "" || len(value) > 1024 || strings.ContainsRune(value, 0) {
		return services.ErrInvalidCredential
	}
	return nil
}

func deviceEndpoint(h *services.Http, oauth *OAuth) (*url.URL, error) {
	issuer, err := services.ParseURL(oauth.Issuer)
	if err != nil {
		return nil, services.ErrUnconfigured
	}
	var metadata struct {
		Issuer   *string  `json:"issuer"`
		Endpoint *string  `json:"device_authorization_endpoint"`
		Grants   []string `json:"grant_types_supported"`
	}
	if err := wellKnown(h, issuer, &metadata); err != nil {
		return nil, err
	}
	if metadata.Issuer == nil {
		return nil, services.ErrProtocol
	}
	if metadata.Endpoint == nil {
		return nil, services.ErrUnconfigured
	}
	endpoint, err := services.ParseURL(*metadata.Endpoint)
	if err != nil {
		return nil, services.ErrProtocol
	}
	if !sameIssuer(*metadata.Issuer, oauth.Issuer) || !slices.Contains(metadata.Grants, deviceGrant) ||
		!services.SameOrigin(endpoint, issuer) || endpoint.EscapedPath() != "/oauth/device_authorization" ||
		!services.Plain(endpoint) {
		return nil, services.ErrUnconfigured
	}
	return endpoint, nil
}

// diagnostic usa solo etiquetas cerradas: ni IDs, ni cuerpos, ni texto remoto.
func diagnostic(path string, response *services.Response) string {
	stage := "unrecognized"
	switch path[strings.LastIndexByte(path, '/')+1:] {
	case "client":
		stage = "client"
	case "sign_ins":
		stage = "sign_in"
	case "sign_ups":
		stage = "sign_up"
	case "prepare_first_factor":
		stage = "prepare_first_factor"
	case "prepare_verification":
		stage = "prepare_verification"
	case "attempt_first_factor":
		stage = "attempt_first_factor"
	case "attempt_verification":
		stage = "attempt_verification"
	case "reset_password":
		stage = "reset_password"
	case "device":
		stage = "device_approval"
	}
	var body any
	_ = response.JSON(&body)
	code, present := text(body, "errors", "0", "code")
	switch {
	case present && slices.Contains([]string{"form_identifier_not_found", "form_password_incorrect",
		"form_code_incorrect", "form_param_format_invalid", "form_param_missing", "form_password_pwned",
		"form_password_length_too_short", "verification_failed", "verification_expired", "captcha_invalid",
		"captcha_missing_token", "strategy_for_user_invalid", "form_param_value_invalid",
		"native_api_disabled", "too_many_requests"}, code):
	case !present && response.Status >= 200 && response.Status < 300:
		code = "none"
	default:
		code = "unrecognized"
	}
	return fmt.Sprintf("account-email: stage=%s status=%d clerk_code=%s", stage, response.Status, code)
}

func rejection(response *services.Response) error {
	var body any
	_ = response.JSON(&body)
	list, _ := at(body, "errors").([]any)
	var codes []string
	for _, item := range list {
		if code, ok := text(item, "code"); ok {
			codes = append(codes, code)
		}
	}
	has := func(match func(string) bool) bool { return slices.ContainsFunc(codes, match) }
	switch {
	case slices.Contains(codes, "form_identifier_not_found"):
		return services.ErrNotFound
	case slices.Contains(codes, "form_password_pwned"):
		return services.ErrCompromisedPassword
	case has(func(c string) bool {
		return strings.Contains(c, "captcha") || strings.Contains(c, "protect") ||
			strings.Contains(c, "strategy") || strings.Contains(c, "not_allowed")
	}):
		return services.ErrUnsupported
	case has(func(c string) bool {
		return strings.HasPrefix(c, "form_password_") && c != "form_password_incorrect"
	}):
		return services.ErrWeakPassword
	case has(func(c string) bool {
		return c == "form_password_incorrect" || c == "form_code_incorrect" ||
			c == "verification_failed" || c == "form_param_format_invalid"
	}):
		return services.ErrInvalidCredential
	}
	return services.ErrDenied
}

func (l *login) signup() bool {
	return l.mode == ipc.EmailModeSignUpCode || l.mode == ipc.EmailModeSignUpPassword
}

func (l *login) strategy() string {
	if l.mode == ipc.EmailModeRecovery {
		return "reset_password_email_code"
	}
	return "email_code"
}

func (l *login) collection() string {
	if l.signup() {
		return "v1/client/sign_ups"
	}
	return "v1/client/sign_ins"
}

func (l *login) path(suffix string) (string, error) {
	current, err := id(l.id)
	if err != nil {
		return "", err
	}
	return l.collection() + "/" + current + "/" + suffix, nil
}

func (l *login) request(h *services.Http, issuer, path string, fields []services.Pair, now uint64) (any, error) {
	if now >= l.expiresAt {
		return nil, services.ErrExpired
	}
	if now < l.blockedUntil {
		return nil, services.ErrBusy
	}
	base, err := services.ParseURL(issuer)
	if err != nil {
		return nil, services.ErrProtocol
	}
	u, err := services.Join(base, path)
	if err != nil {
		return nil, services.ErrProtocol
	}
	response, err := h.NativeForm(u, fields, l.client.Expose())
	if err != nil {
		return nil, err
	}
	if response.ClientToken != nil {
		// Authorization de la respuesta lleva el JWT de cliente, sin "Bearer".
		token := strings.TrimPrefix(response.ClientToken.Expose(), "Bearer ")
		if token == "" || len(token) > tokenLimit || strings.ContainsAny(token, " \t\n\f\r") {
			return nil, services.ErrProtocol
		}
		l.client = services.Secret(token)
	}
	fmt.Fprintln(os.Stderr, diagnostic(path, response))
	if response.Status == 429 {
		wait := uint64(cooldown)
		if response.RetryAfter != nil {
			wait = *response.RetryAfter
		}
		l.blockedUntil = now + min(max(wait, 1), 600)
		return nil, services.ErrBusy
	}
	if response.Status == 400 || response.Status == 422 {
		err := rejection(response)
		if err == services.ErrUnsupported {
			l.stage = ipc.EmailStageHostedRequired
		}
		return nil, err
	}
	if err := response.Success(); err != nil {
		return nil, err
	}
	var value any
	if err := response.JSON(&value); err != nil {
		return nil, err
	}
	if l.client == "" {
		return nil, services.ErrProtocol
	}
	return value, nil
}

func (l *login) hosted() error {
	l.stage = ipc.EmailStageHostedRequired
	return services.ErrUnsupported
}

func (l *login) observe(value any) error {
	response := at(value, "response")
	raw, ok := text(response, "id")
	if !ok {
		return services.ErrProtocol
	}
	incoming, err := id(raw)
	if err != nil || l.id != "" && incoming != l.id {
		return services.ErrProtocol
	}
	l.id = incoming
	status, ok := text(response, "status")
	if !ok {
		return services.ErrProtocol
	}
	state := "unrecognized"
	switch status {
	case "complete", "needs_first_factor", "needs_new_password", "missing_requirements",
		"needs_second_factor", "needs_client_trust", "needs_protect_check":
		state = status
	}
	fmt.Fprintln(os.Stderr, "account-email: stage=observe state="+state)
	switch {
	case status == "complete":
		sessionID, ok := text(response, "created_session_id")
		if _, err := id(sessionID); !ok || err != nil {
			return services.ErrProtocol
		}
		sessions, ok := at(value, "client", "sessions").([]any)
		if !ok {
			return services.ErrProtocol
		}
		i := slices.IndexFunc(sessions, func(s any) bool { got, _ := text(s, "id"); return got == sessionID })
		if i < 0 {
			return services.ErrProtocol
		}
		session := sessions[i].(map[string]any)
		if got, _ := text(session, "status"); got != "active" {
			return l.hosted()
		}
		// Las tareas pendientes de la sesión van antes de autorizar OAuth.
		if tasks, present := session["tasks"]; present {
			if list, ok := tasks.([]any); !ok || len(list) != 0 {
				return l.hosted()
			}
		}
		l.session = sessionID
		subject, ok := text(session, "user", "id")
		if _, err := id(subject); !ok || err != nil {
			return services.ErrProtocol
		}
		l.subject = subject
		l.stage = ipc.EmailStageConsent
	case status == "needs_new_password" && l.mode == ipc.EmailModeRecovery:
		l.stage = ipc.EmailStageNewPassword
	case status == "needs_first_factor" && !l.signup():
		l.emailID = ""
		factors, _ := at(response, "supported_first_factors").([]any)
		for _, factor := range factors {
			if got, _ := text(factor, "strategy"); got == l.strategy() {
				l.emailID, _ = text(factor, "email_address_id")
				break
			}
		}
		l.stage = ipc.EmailStageCode
	case status == "missing_requirements" && l.signup():
		missing, ok1 := at(response, "missing_fields").([]any)
		unverified, ok2 := at(response, "unverified_fields").([]any)
		if !ok1 || len(missing) != 0 || !ok2 || len(unverified) != 1 || unverified[0] != "email_address" {
			return l.hosted()
		}
		l.stage = ipc.EmailStageCode
	default:
		return l.hosted()
	}
	return nil
}

// deviceCode solo se aprueba si se ha creado aquí: no hay user_code por IPC.
func (l *login) deviceCode(h *services.Http, oauth *OAuth, now uint64) (services.Secret, error) {
	// Con bloqueo por 429 cada clic no envía una petición evitable.
	if now < l.blockedUntil {
		return "", services.ErrBusy
	}
	response, err := h.PostForm(l.deviceEndpoint, []services.Pair{
		{"client_id", oauth.ClientID}, {"scope", "openid profile offline_access"},
	})
	if err != nil {
		return "", err
	}
	if err := response.Success(); err != nil {
		return "", err
	}
	var device struct {
		DeviceCode services.Secret `json:"device_code"`
		UserCode   services.Secret `json:"user_code"`
		ExpiresIn  uint64          `json:"expires_in"`
		Interval   uint64          `json:"interval"`
	}
	if err := response.JSON(&device); err != nil {
		return "", err
	}
	if device.ExpiresIn == 0 || device.ExpiresIn > 3600 || device.Interval == 0 || device.Interval > 60 ||
		device.DeviceCode == "" || len(device.DeviceCode) > 4096 || device.UserCode == "" || len(device.UserCode) > 256 {
		return "", services.ErrProtocol
	}
	if _, err := l.request(h, oauth.Issuer, "v1/me/oauth/device",
		[]services.Pair{{"user_code", device.UserCode.Expose()}, {"approved", "true"}}, now); err != nil {
		return "", err
	}
	l.interval = device.Interval
	l.expiresAt = min(l.expiresAt, now+device.ExpiresIn)
	return device.DeviceCode, nil
}

func (l *login) prepare(h *services.Http, issuer string, now uint64) error {
	suffix := "prepare_first_factor"
	if l.signup() {
		suffix = "prepare_verification"
	}
	path, err := l.path(suffix)
	if err != nil {
		return err
	}
	fields := []services.Pair{{"strategy", l.strategy()}}
	if !l.signup() {
		if l.emailID == "" {
			return services.ErrUnsupported
		}
		emailID, err := id(l.emailID)
		if err != nil {
			return err
		}
		fields = append(fields, services.Pair{"email_address_id", emailID})
	}
	value, err := l.request(h, issuer, path, fields, now)
	if err != nil {
		return err
	}
	if err := l.observe(value); err != nil {
		return err
	}
	if l.stage != ipc.EmailStageCode {
		return services.ErrProtocol
	}
	l.sentAt = &now
	return nil
}

// EmailReply es la vista del formulario; err es nil si no hubo fallo.
func (a *Account) EmailReply(now uint64, err error) ipc.ServicesReply {
	stage := ipc.EmailStageForm
	switch {
	case errors.Is(err, services.ErrUnconfigured), errors.Is(err, services.ErrUnsupported):
		stage = ipc.EmailStageHostedRequired
	case a.email != nil:
		stage = a.email.stage
	}
	until := a.emailBlock
	if l := a.email; l != nil {
		until = max(until, l.blockedUntil)
		if l.sentAt != nil {
			until = max(until, *l.sentAt+cooldown)
		}
	}
	reply := ipc.ServicesReply{
		Result: ipc.ServicesReplyEmail, Stage: stage, RetryAfterSeconds: until - min(until, now),
		Message: map[ipc.EmailStage]string{
			ipc.EmailStageForm:           "Introduce tu email",
			ipc.EmailStageCode:           "Introduce el código enviado a tu email",
			ipc.EmailStageNewPassword:    "Elige una contraseña nueva",
			ipc.EmailStageConsent:        "Autoriza el acceso de Vantare a tu identidad y perfil",
			ipc.EmailStageAuthorizing:    "Esperando la confirmación de Clerk. Puedes volver para cancelar.",
			ipc.EmailStageHostedRequired: "Esta cuenta necesita completar un paso en el navegador",
		}[stage],
	}
	if err == nil {
		return reply
	}
	technical := err.Error()
	reply.Error = &technical
	var known services.Error
	errors.As(err, &known)
	switch known {
	case services.ErrNotFound:
		reply.Message = "Esta cuenta no existe: crea una cuenta o revisa el email."
	case services.ErrDenied, services.ErrAuthentication:
		reply.Message = "El servicio de acceso rechazó la petición. Reintenta o continúa en el navegador."
	case services.ErrInvalidCredential:
		reply.Message = "Revisa el email, la contraseña o el código. No se pudo verificar el acceso."
	case services.ErrBusy:
		reply.Message = "Espera antes de volver a intentarlo."
	case services.ErrExpired, services.ErrCanceled:
		reply.Message = "El código ha caducado o el acceso se reinició. Pide otro código para continuar."
	case services.ErrPending:
		reply.Message = "Clerk aún no ha confirmado la autorización. Espera unos segundos y pulsa «Autorizar» otra vez."
	case services.ErrStorage:
		reply.Message = "No se pudo guardar la sesión. Vuelve a iniciar el acceso para continuar."
	case services.ErrWeakPassword:
		reply.Message = "La contraseña es demasiado débil o corta. Elige una más larga y menos común."
	case services.ErrCompromisedPassword:
		reply.Message = "Esta contraseña apareció en una filtración. Elige una contraseña diferente."
	case services.ErrUnsupported, services.ErrUnconfigured:
		reply.Message = "Este acceso no está disponible aquí o necesita un paso adicional. Continúa en el navegador."
	default:
		reply.Message = technical
	}
	return reply
}

// EmailPending: hay un acceso por correo en curso.
func (a *Account) EmailPending() bool { return a.email != nil }

// ExchangeEmail hace un solo intento por comando: entre intentos se puede
// cancelar o cerrar sesión. (nil, nil) si aún no toca o no está aprobado.
func (a *Account) ExchangeEmail(h *services.Http, ticket *Exchange, now uint64) (*Completion, error) {
	l := a.email
	if l == nil {
		return nil, services.ErrCanceled
	}
	if ticket != nil {
		l.pending = &pending{ticket, min(now+30, l.expiresAt), now, l.interval}
	}
	p := l.pending
	if p == nil {
		return nil, nil
	}
	l.pending = nil
	if now > p.deadline {
		l.stage = ipc.EmailStageConsent
		return nil, services.ErrPending
	}
	if now < p.next {
		l.pending = p
		return nil, nil
	}
	completion, err := p.exchange.Run(h, now)
	if errors.Is(err, services.ErrPending) || errors.Is(err, services.ErrBusy) {
		if errors.Is(err, services.ErrBusy) {
			p.interval += 5
		}
		p.next = now + p.interval
		if p.next > p.deadline {
			l.stage = ipc.EmailStageConsent
			return nil, services.ErrPending
		}
		l.stage, l.pending = ipc.EmailStageAuthorizing, p
		return nil, nil
	}
	l.stage = ipc.EmailStageConsent
	if err != nil {
		return nil, err
	}
	a.EndEmailSession(h)
	// El canje consumió el intento; si luego falla guardar, se empieza de nuevo.
	a.email = nil
	return completion, nil
}

// EndEmailSession cierra (mejor esfuerzo) la sesión FAPI creada por el acceso.
func (a *Account) EndEmailSession(h *services.Http) {
	l := a.email
	if l == nil {
		return
	}
	current := l.session
	l.session = ""
	if _, err := id(current); err != nil || l.client == "" {
		return
	}
	issuer, err := services.ParseURL(a.oauth.Issuer)
	if err != nil {
		return
	}
	if u, err := services.Join(issuer, "v1/client/sessions/"+current+"/end"); err == nil {
		_, _ = h.NativeForm(u, nil, l.client.Expose())
	}
}

func (a *Account) beginEmail(h *services.Http, action ipc.EmailAction, now uint64) error {
	if a.email != nil && now < a.email.blockedUntil || now < a.emailBlock {
		return services.ErrBusy
	}
	email := strings.TrimSpace(action.Email)
	if len(email) > 254 || !strings.Contains(email, "@") ||
		strings.ContainsFunc(email, func(r rune) bool { return r <= ' ' || r == 0x7f }) {
		return services.ErrInvalidCredential
	}
	withPassword := action.Mode == ipc.EmailModeSignInPassword || action.Mode == ipc.EmailModeSignUpPassword
	if withPassword {
		if err := password(action.Password); err != nil {
			return err
		}
	}
	a.EndEmailSession(h)
	a.CancelLogin()
	endpoint, err := deviceEndpoint(h, &a.oauth)
	if err != nil {
		return err
	}
	l := &login{mode: action.Mode, stage: ipc.EmailStageForm, expiresAt: now + 600, deviceEndpoint: endpoint, interval: 5}
	a.email = l
	if _, err := l.request(h, a.oauth.Issuer, "v1/client", nil, now); err != nil {
		return err
	}
	key := "identifier"
	if l.signup() {
		key = "email_address"
	}
	fields := []services.Pair{{key, email}}
	if withPassword {
		fields = append(fields, services.Pair{"password", action.Password})
		if !l.signup() {
			fields = append(fields, services.Pair{"strategy", "password"})
		}
	}
	value, err := l.request(h, a.oauth.Issuer, l.collection(), fields, now)
	if err != nil {
		return err
	}
	if err := l.observe(value); err != nil {
		return err
	}
	if l.stage != ipc.EmailStageCode {
		return nil
	}
	if action.Mode == ipc.EmailModeSignInPassword {
		return l.hosted()
	}
	return l.prepare(h, a.oauth.Issuer, now)
}

func (a *Account) syncBlock() {
	if a.email != nil {
		a.emailBlock = max(a.emailBlock, a.email.blockedUntil)
	}
}

// EmailAction aplica un paso del formulario; devuelve el canje tras «Autorizar».
func (a *Account) EmailAction(h *services.Http, action ipc.EmailAction, now uint64) (*Exchange, error) {
	a.syncBlock()
	exchange, err := a.emailStep(h, action, now)
	a.syncBlock()
	return exchange, err
}

func (a *Account) emailStep(h *services.Http, action ipc.EmailAction, now uint64) (*Exchange, error) {
	switch action.Action {
	case ipc.EmailActionCancel:
		a.EndEmailSession(h)
		a.CancelLogin()
		return nil, nil
	case ipc.EmailActionBegin:
		return nil, a.beginEmail(h, action, now)
	}
	l := a.email
	if l == nil {
		return nil, services.ErrCanceled
	}
	if now >= l.expiresAt {
		a.EndEmailSession(h)
		a.CancelLogin()
		return nil, services.ErrExpired
	}
	// Un paso del intento actual con sus campos.
	step := func(suffix string, fields []services.Pair) error {
		path, err := l.path(suffix)
		if err != nil {
			return err
		}
		value, err := l.request(h, a.oauth.Issuer, path, fields, now)
		if err != nil {
			return err
		}
		return l.observe(value)
	}
	switch {
	case action.Action == ipc.EmailActionVerify && l.stage == ipc.EmailStageCode:
		if len(action.Code) != 6 || strings.Trim(action.Code, "0123456789") != "" {
			return nil, services.ErrInvalidCredential
		}
		suffix := "attempt_first_factor"
		if l.signup() {
			suffix = "attempt_verification"
		}
		return nil, step(suffix, []services.Pair{{"strategy", l.strategy()}, {"code", action.Code}})
	case action.Action == ipc.EmailActionReset && l.stage == ipc.EmailStageNewPassword:
		if err := password(action.Password); err != nil {
			return nil, err
		}
		return nil, step("reset_password", []services.Pair{{"password", action.Password},
			{"sign_out_of_other_sessions", strconv.FormatBool(action.SignOutOfOtherSessions)}})
	case action.Action == ipc.EmailActionResend && l.stage == ipc.EmailStageCode:
		if l.sentAt != nil && now < *l.sentAt+cooldown {
			return nil, services.ErrBusy
		}
		return nil, l.prepare(h, a.oauth.Issuer, now)
	case action.Action == ipc.EmailActionFinish && l.stage == ipc.EmailStageConsent:
		code, err := l.deviceCode(h, &a.oauth, now)
		if err != nil {
			return nil, err
		}
		if l.subject == "" {
			return nil, services.ErrAuthentication
		}
		// La aprobación es explícita; AccountPoll continúa el mismo grant.
		return &Exchange{
			oauth: a.oauth, generation: a.generation, grant: grant{device: code},
			previous: &Identity{a.oauth.Issuer, l.subject},
		}, nil
	}
	return nil, services.ErrProtocol
}
