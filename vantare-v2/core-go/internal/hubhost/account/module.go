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

func (*Module) Methods() []string { return orders.Methods() }
func (*Module) Topics() []string  { return []string{"account"} }

func (m *Module) view(h module.Host) View {
	status := h.Status()
	view := m.state.view(status.Access, h.Now(), m.wall())
	if m.state.reducer.sessionKnown() {
		view.Person = status.Person
	}
	return view
}

// current responde con la vista, o con el fallo.
func (m *Module) current(h module.Host, err error) (any, error) {
	if err != nil {
		return nil, err
	}
	return module.Reply(m.view(h), nil)
}

// ask encola una orden de usuario y la anota solo si se acepta.
func (m *Module) ask(c module.Call, op operation, command ipc.ServicesCommand) error {
	if err := m.state.canStart(op); err != nil {
		return err
	}
	remote := &module.Remote{
		Kind:    "account/" + strconv.Itoa(int(op)) + "/" + c.Method,
		Command: command,
		Done: func(h module.Host, value any, err error) (any, error) {
			return m.current(h, m.finish(h, op, value, err, false))
		},
	}
	if err := c.Ask(c.ID, c.Method, remote); err != nil {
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
	case ipc.ServicesReplyCloudAccount:
		// Cuenta eliminada: el perfil de piloto y lo de la identidad se olvidan.
		if answer.Cloud.SignedOut && m.options.IdentityChanging != nil {
			m.options.IdentityChanging()
		}
	case ipc.ServicesReplyBillingPortal:
		url, ok := normalized(answer.URL, checkoutHosts)
		if !ok {
			return module.ErrDenied
		}
		return m.open(url)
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

func (m *Module) openPortal(now time.Time) error {
	if err := m.state.canStart(opProfile); err != nil {
		return err
	}
	if err := m.state.reserveBrowser(now, false); err != nil {
		return err
	}
	raw := portal()
	if raw == "" {
		return module.ErrUnsupported
	}
	url, ok := normalized(raw, portalHosts())
	if !ok {
		return module.ErrDenied
	}
	return m.open(url)
}

// asks pide a los servicios la operación que toque.
func asks(op func(*state) operation) module.Order[*Module] {
	return module.Plain(func(m *Module, c module.Call) (any, error) { return m.askPlain(c, op(m.state)) })
}

func always(op operation) func(*state) operation { return func(*state) operation { return op } }

func (m *Module) askPlain(c module.Call, op operation) (any, error) {
	return nil, m.ask(c, op, ipc.ServicesCommand{Command: opCommands[op]})
}

var orders = module.Orders[*Module]{
	"account.get":    module.Plain(func(m *Module, c module.Call) (any, error) { return m.current(c, nil) }),
	"account.choose": module.Plain(func(m *Module, c module.Call) (any, error) { return m.current(c, m.state.choose()) }),
	"account.back": module.Plain(func(m *Module, c module.Call) (any, error) {
		return m.current(c, m.state.back(c.Status().Access))
	}),
	"account.refresh": module.Plain(func(m *Module, c module.Call) (any, error) {
		m.state.wantCloud()
		return m.current(c, nil)
	}),
	"account.delete": module.On(func(m *Module, c module.Call, p *struct {
		ConfirmEmail ConfirmEmail `json:"confirmEmail"`
	}) (any, error) {
		if err := m.state.canDelete(string(p.ConfirmEmail)); err != nil {
			return nil, err
		}
		return nil, m.ask(c, opDelete, ipc.ServicesCommand{
			Command: ipc.ServicesCommandCloudAccountDelete, ConfirmEmail: string(p.ConfirmEmail),
		})
	}),
	"account.purchaseStop": module.Plain(func(m *Module, c module.Call) (any, error) {
		m.state.stopPurchase("Espera detenida. Puedes comprobar el acceso manualmente.")
		return m.current(c, nil)
	}),
	"account.begin": asks(always(opBegin)),
	"account.cancel": module.Plain(func(m *Module, c module.Call) (any, error) {
		if m.state.loggingOut() {
			return m.current(c, nil)
		}
		return m.askPlain(c, opCancel)
	}),
	"account.copyLink": asks(always(opCopy)),
	"account.logout":   asks(always(opLogout)),
	"account.check": asks(func(s *state) operation {
		if s.signedIn() {
			return opCheck
		}
		return opStatus
	}),
	"account.photoRefresh": asks(always(opProfile)),
	"account.deviceReset":  asks(always(opReset)),
	"account.retry":        asks((*state).retryOperation),
	"account.portal": module.On(func(m *Module, c module.Call, p *struct {
		Page string `json:"page"`
	}) (any, error) {
		switch p.Page {
		case "profile":
			return m.current(c, m.openPortal(c.Now()))
		case "billing":
			if err := m.state.canStart(opBilling); err != nil {
				return nil, err
			}
			if err := m.state.reserveBrowser(c.Now(), false); err != nil {
				return nil, err
			}
			return nil, m.ask(c, opBilling, ipc.ServicesCommand{Command: ipc.ServicesCommandBillingPortal})
		}
		return nil, errors.New("account: página desconocida")
	}),
	"account.purchase": module.On(func(m *Module, c module.Call, p *struct {
		Product string `json:"product"`
	}) (any, error) {
		product, ok := products[p.Product]
		if !ok {
			return nil, errors.New("account: producto desconocido")
		}
		if err := m.state.canStart(opPurchase); err != nil {
			return nil, err
		}
		if err := m.state.browserAvailable(c.Now(), true); err != nil {
			return nil, err
		}
		return nil, m.ask(c, opPurchase, ipc.ServicesCommand{Command: ipc.ServicesCommandPurchase, Product: product})
	}),
	"account.email": module.On(func(m *Module, c module.Call, p *struct {
		Action EmailIntent `json:"action"`
	}) (any, error) {
		switch p.Action.Action {
		case "open":
			return m.current(c, m.state.openEmail(p.Action.Mode, c.Now()))
		case "cancel":
			if m.state.loggingOut() {
				return m.current(c, nil)
			}
			_, err := m.askPlain(c, opCancel)
			if err == module.ErrLater {
				m.state.form = nil
			}
			return nil, err
		}
		command, err := m.state.emailCommand(p.Action, c.Now())
		if err != nil {
			return nil, err
		}
		return nil, m.ask(c, opEmail, command)
	}),
}

// Request implementa [module.Module].
func (m *Module) Request(h module.Host, id uint32, method string, params json.RawMessage) (any, error) {
	return orders.Request(m, h, id, method, params)
}

// Subscribe manda la vista actual.
func (m *Module) Subscribe(h module.Host, topic string) error {
	view := m.view(h)
	m.last = &view
	return h.Emit(topic, module.ValueOf(view))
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
	return h.Emit("account", module.ValueOf(view))
}

// SignedIn dice si los servicios confirman una sesión.
func (m *Module) SignedIn() bool { return m.state.signedIn() }
