package preview

import (
	"encoding/json"
	"errors"
	"testing"
	"time"
	"vantare/core/internal/ipc"

	"vantare/core/internal/hubhost/module"
)

type idle struct{ busy, cancelled bool }

func (i *idle) Busy() bool                 { return i.busy }
func (i *idle) Start(Job, time.Time) error { i.busy = true; return nil }
func (i *idle) Cancel()                    { i.busy, i.cancelled = false, true }
func (i *idle) Poll(time.Time) (Image, bool, *module.Error) {
	return Image{}, false, nil
}

type host struct {
	module.Host
	replies []error
}

func (h *host) Reply(_ uint32, _ string, _ any, err error) error {
	h.replies = append(h.replies, err)
	return nil
}
func (*host) Status() module.CoreStatus {
	return module.CoreStatus{Access: module.AccessView{Verified: true}}
}
func (*host) Policy() any    { return nil }
func (*host) Now() time.Time { return time.Time{} }
func (*host) Closing() bool  { return false }

// Un cierre que se cancela no deja la vista previa denegada para siempre.
func TestClosingCancelsTheCaptureOnly(t *testing.T) {
	c, h := &idle{busy: true}, &host{}
	m := &Module{Capturer: c}
	if err := m.Closing(h); err != nil || !c.cancelled || len(h.replies) != 1 || h.replies[0] != module.ErrDenied {
		t.Fatal(err, h.replies)
	}
	if err := m.Closing(h); err != nil || len(h.replies) != 1 {
		t.Fatal("sin captura no se contesta")
	}
}

type denying struct {
	host
	closing bool
	account string
}

func (h *denying) Closing() bool { return h.closing }
func (*denying) Policy() any     { return ipc.Policy{Catalog: ipc.CatalogAccessFree} }
func (h *denying) Status() module.CoreStatus {
	s := h.host.Status()
	s.AccountGeneration = &h.account
	return s
}

// Con un cierre pendiente no se empieza; y la imagen pedida por otra cuenta no se
// entrega.
func TestNoCaptureWhileClosingOrForAnotherAccount(t *testing.T) {
	body := json.RawMessage(`{"method":"preview.render","target":{"kind":"catalog","widget":"delta"},"scene":"demo","scale":"1"}`)
	c, h := &idle{}, &denying{closing: true, account: "a"}
	m := &Module{Capturer: c, Fixtures: fixtures}
	if _, err := m.Request(h, 1, "preview.render", body); err != module.ErrDenied || c.busy {
		t.Fatal(err)
	}
	h.closing = false
	if _, err := m.Request(h, 1, "preview.render", body); err != module.ErrLater || !c.busy {
		t.Fatal(err)
	}
	h.account = "b"
	if err := m.Tick(h); err != nil || !c.cancelled || len(h.replies) != 1 || h.replies[0] != module.ErrDenied {
		t.Fatal(err, h.replies)
	}
}

// Un widget que no existe no es un rechazo que se conteste: cierra la sesión.
func TestAnUnknownWidgetClosesTheSession(t *testing.T) {
	c := &idle{}
	_, err := (&Module{Capturer: c}).Request(&denying{account: "a"}, 1, "preview.render",
		json.RawMessage(`{"method":"preview.render","target":{"kind":"catalog","widget":"radar3"},"scene":"demo","scale":"1"}`))
	var answered *module.Error
	if err == nil || errors.As(err, &answered) || c.busy {
		t.Fatal(err)
	}
}
