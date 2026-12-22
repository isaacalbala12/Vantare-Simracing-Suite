package preview

import (
	"testing"
	"time"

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

// Un cierre que se cancela no deja la vista previa denegada para siempre.
func TestClosingCancelsTheCaptureOnly(t *testing.T) {
	c, h := &idle{busy: true}, &host{}
	m := &Module{Capturer: c}
	if err := m.Closing(h); err != nil || !c.cancelled || len(h.replies) != 1 || h.replies[0] != module.ErrDenied {
		t.Fatal(err, h.replies)
	}
	if closing(h) {
		t.Fatal("el cierre quedó recordado")
	}
	if err := m.Closing(h); err != nil || len(h.replies) != 1 {
		t.Fatal("sin captura no se contesta")
	}
}
