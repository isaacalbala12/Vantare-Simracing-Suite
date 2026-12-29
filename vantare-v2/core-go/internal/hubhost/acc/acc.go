// Package acc activa el broadcasting de Assetto Corsa Competizione, solo cuando
// la persona lo pide. La contraseña no sale de aquí.
package acc

import (
	"encoding/json"
	"errors"

	setup "vantare/core/internal/acc"
	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/launcher"
)

// View es AccView: state "absent" (sin ACC), "off", "byVantare", "already" o
// "blocked"; reason solo en "blocked".
type View struct {
	State    string  `json:"state"`
	Reason   *string `json:"reason"`
	GameOpen bool    `json:"gameOpen"`
	Port     bool    `json:"port"`
	Password bool    `json:"password"`
}

// Module atiende acc.*.
type Module struct {
	Installed func() bool
	// GameOpen dice si ACC está abierto; si no se puede mirar, error.
	GameOpen func() (bool, error)
	Path     func() (string, error)
}

// New mira este equipo.
func New(document func() launcher.Document) *Module {
	return &Module{
		Installed: launcher.AccInstalled,
		GameOpen: func() (bool, error) {
			_, open, err := launcher.RunningGames(document())
			return open, err
		},
		Path: setup.ConfigPath,
	}
}

func (m *Module) view() View {
	open, err := m.GameOpen()
	// Sin saber si está abierto, no se escribe.
	open = open || err != nil
	if !open && !m.Installed() {
		return View{State: "absent"}
	}
	path, err := m.Path()
	if err != nil {
		reason := setup.BlockedUnreadable
		return View{State: string(setup.SetupBlocked), Reason: &reason, GameOpen: open}
	}
	found := setup.Inspect(path)
	view := View{State: string(found.State), GameOpen: open, Port: found.Port, Password: found.Password}
	if found.Blocked != "" {
		view.Reason = &found.Blocked
	}
	return view
}

// change escribe solo con ACC instalado y cerrado: no se sabe si el juego
// reescribe el archivo al salir.
func (m *Module) change(write func(string) error) (any, error) {
	view := m.view()
	if view.State == "absent" || view.GameOpen {
		return module.Reply(view, nil)
	}
	path, err := m.Path()
	if err != nil {
		return nil, module.ErrIO
	}
	var blocked setup.BlockedError
	if err := write(path); errors.As(err, &blocked) {
		view = m.view()
		reason := string(blocked)
		view.State, view.Reason = string(setup.SetupBlocked), &reason
		return module.Reply(view, nil)
	} else if err != nil {
		return nil, module.ErrIO
	}
	return module.Reply(m.view(), nil)
}

var orders = module.Orders[*Module]{
	"acc.get": module.Plain(func(m *Module, _ module.Call) (any, error) { return module.Reply(m.view(), nil) }),
	"acc.enable": module.Plain(func(m *Module, _ module.Call) (any, error) {
		return m.change(setup.Enable)
	}),
	"acc.disable": module.Plain(func(m *Module, _ module.Call) (any, error) {
		return m.change(setup.Disable)
	}),
}

func (*Module) Methods() []string { return orders.Methods() }
func (*Module) Topics() []string  { return nil }

func (m *Module) Request(h module.Host, id uint32, method string, params json.RawMessage) (any, error) {
	return orders.Request(m, h, id, method, params)
}
