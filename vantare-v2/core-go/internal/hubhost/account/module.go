package account

import (
	"encoding/json"
	"errors"
	"reflect"
	"strconv"
	"time"

	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/ipc"
	"vantare/core/internal/services"
)

type reply struct {
	Value View `json:"value"`
}

// Options son los efectos que no decide este paquete.
type Options struct {
	// Browser abre una URL ya validada en el navegador del usuario.
	Browser func(url string) error
	// IdentityChanging avisa al aceptarse un inicio o un cierre de sesión.
	IdentityChanging func()
}

// Module atiende account.*.
type Module struct {
	options Options
	state   *state
	last    *View
	// copy y wall se sustituyen en las pruebas: nunca se toca el portapapeles real.
	copy func(string) error
	wall func() uint64
}

// New crea el módulo.
func New(options Options) *Module {
	return &Module{options: options, state: newState(), copy: copyText, wall: ipc.NowMS}
}

func (*Module) Methods() []string {
	return []string{"account.get", "account.begin", "account.cancel", "account.copyLink", "account.email",
		"account.logout", "account.check", "account.photoRefresh", "account.portal", "account.purchase",
		"account.purchaseStop", "account.deviceReset", "account.retry", "account.back", "account.choose"}
}
func (*Module) Topics() []string { return []string{"account"} }

func (m *Module) view(h module.Host) View {
	status := h.Status()
	view := m.state.view(status.Access, h.Now(), m.wall())
	if m.state.reducer.sessionKnown() {
		view.Person = status.Person
	}
	return view
}

func (m *Module) current(h module.Host) (any, error) { return reply{m.view(h)}, nil }

// ask encola una orden de usuario y la anota solo si se acepta.
func (m *Module) ask(h module.Host, id uint32, method string, op operation, command ipc.ServicesCommand) error {
	if err := m.state.canStart(op); err != nil {
		return err
	}
	remote := &module.Remote{
		Kind:    "account/" + strconv.Itoa(int(op)) + "/" + method,
		Command: command,
		Done: func(h module.Host, value any, err error) (any, error) {
			if err := m.finish(h, op, value, err, false); err != nil {
				return nil, err
			}
			return m.current(h)
		},
	}
	if err := h.Ask(id, method, remote); err != nil {
		return err
	}
	m.state.accepted(op, observationOf(command))
	if (op == opBegin || op == opLogout) && m.options.IdentityChanging != nil {
		m.options.IdentityChanging()
	}
	return module.ErrLater
}

func (m *Module) open(url string) error {
	if m.options.Browser == nil || m.options.Browser(url) != nil {
		return module.ErrIO
	}
	return nil
}

func (m *Module) finish(h module.Host, op operation, value any, failed error, background bool) error {
	now := h.Now()
	answer, ok := value.(ipc.ServicesReply)
	if failed == nil && !ok {
		failed = module.ErrDenied
	}
	if failed != nil {
		var known *module.Error
		if errors.As(failed, &known) {
			m.state.failed(op, known, background, now)
		} else {
			m.state.failed(op, failed, background, now)
		}
		return failed
	}
	if err := m.state.complete(op, answer, background, now); err != nil {
		return err
	}
	switch answer.Result {
	case ipc.ServicesReplyAccountLink:
		// Un enlace tardío no se copia tras cancelar o cerrar sesión.
		if !m.state.canCopy() {
			return module.ErrDenied
		}
		url, ok := loginURL(string(answer.AccountLinkURL), services.ClerkIssuer)
		if !ok {
			return module.ErrDenied
		}
		if err := m.copy(url); err != nil {
			return err
		}
		m.state.reducer.linkCopied = true
	case ipc.ServicesReplyCheckout:
		if err := m.state.reserveBrowser(now, true); err != nil {
			return err
		}
		url, ok := checkoutURL(answer.URL)
		if !ok {
			return module.ErrDenied
		}
		if err := m.open(url); err != nil {
			return err
		}
		m.state.checkoutOpened(now)
	}
	return nil
}

func (m *Module) openPortal(h module.Host, now time.Time) (any, error) {
	if err := m.state.canStart(opProfile); err != nil {
		return nil, err
	}
	if err := m.state.reserveBrowser(now, false); err != nil {
		return nil, err
	}
	raw := portal()
	if raw == "" {
		return nil, module.ErrUnsupported
	}
	url, ok := normalized(raw, portalHosts())
	if !ok {
		return nil, module.ErrDenied
	}
	if err := m.open(url); err != nil {
		return nil, err
	}
	return m.current(h)
}

// Request implementa [module.Module].
func (m *Module) Request(h module.Host, id uint32, method string, params json.RawMessage) (any, error) {
	var email struct {
		Action EmailIntent `json:"action"`
	}
	var page struct {
		Page string `json:"page"`
	}
	var purchase struct {
		Product string `json:"product"`
	}
	var target any = &struct{}{}
	switch method {
	case "account.email":
		target = &email
	case "account.portal":
		target = &page
	case "account.purchase":
		target = &purchase
	}
	if err := module.Decode(params, target, "method"); err != nil {
		return nil, err
	}
	now := h.Now()
	s := m.state
	var op operation
	switch method {
	case "account.get":
		return m.current(h)
	case "account.choose":
		if err := s.choose(); err != nil {
			return nil, err
		}
		return m.current(h)
	case "account.back":
		if err := s.back(h.Status().Access); err != nil {
			return nil, err
		}
		return m.current(h)
	case "account.purchaseStop":
		s.stopPurchase("Espera detenida. Puedes comprobar el acceso manualmente.")
		return m.current(h)
	case "account.portal":
		if page.Page != "profile" {
			return nil, errors.New("account: página desconocida")
		}
		return m.openPortal(h, now)
	case "account.email":
		switch email.Action.Action {
		case "open":
			if err := s.openEmail(email.Action.Mode, now); err != nil {
				return nil, err
			}
			return m.current(h)
		case "cancel":
			if s.loggingOut() {
				return m.current(h)
			}
			err := m.ask(h, id, method, opCancel, ipc.ServicesCommand{Command: ipc.ServicesCommandAccountCancel})
			if err == module.ErrLater {
				s.form = nil
			}
			return nil, err
		}
		command, err := s.emailCommand(email.Action, now)
		if err != nil {
			return nil, err
		}
		return nil, m.ask(h, id, method, opEmail, command)
	case "account.purchase":
		product, ok := products[purchase.Product]
		if !ok {
			return nil, errors.New("account: producto desconocido")
		}
		if err := s.canStart(opPurchase); err != nil {
			return nil, err
		}
		if err := s.browserAvailable(now, true); err != nil {
			return nil, err
		}
		return nil, m.ask(h, id, method, opPurchase, ipc.ServicesCommand{Command: ipc.ServicesCommandPurchase, Product: product})
	case "account.begin":
		op = opBegin
	case "account.cancel":
		if s.loggingOut() {
			return m.current(h)
		}
		op = opCancel
	case "account.copyLink":
		op = opCopy
	case "account.logout":
		op = opLogout
	case "account.check":
		op = opStatus
		if s.signedIn() {
			op = opCheck
		}
	case "account.photoRefresh":
		op = opProfile
	case "account.deviceReset":
		op = opReset
	case "account.retry":
		op = s.retryOperation()
	default:
		return nil, module.ErrUnsupported
	}
	return nil, m.ask(h, id, method, op, ipc.ServicesCommand{Command: opCommands[op]})
}

// Subscribe manda la vista actual.
func (m *Module) Subscribe(h module.Host, topic string) error {
	view := m.view(h)
	m.last = &view
	return h.Emit(topic, reply{view})
}

// Tick sondea mientras la pantalla mira y publica los cambios.
func (m *Module) Tick(h module.Host) error {
	if !h.Subscribed("account") {
		return nil
	}
	now := h.Now()
	switch p := h.Policy().(type) {
	case ipc.Policy:
		m.state.observePolicy(p, now)
	case *ipc.Policy:
		if p != nil {
			m.state.observePolicy(*p, now)
		}
	}
	// En pista no se sondea.
	if status := h.Status(); !status.Live && !h.Closing() && status.Services == module.Connected {
		if op := m.state.nextBackground(now); op != 0 {
			err := h.Background(ipc.ServicesCommand{Command: opCommands[op]},
				func(h module.Host, value any, err error) error {
					// El fallo ya queda en el estado; no cierra la sesión.
					_ = m.finish(h, op, value, err, true)
					return nil
				})
			if err == nil {
				m.state.backgroundAccepted(op, now)
			}
		}
	}
	view := m.view(h)
	if m.last != nil && reflect.DeepEqual(*m.last, view) {
		return nil
	}
	m.last = &view
	return h.Emit("account", reply{view})
}

// SignedIn dice si los servicios confirman una sesión.
func (m *Module) SignedIn() bool { return m.state.signedIn() }
