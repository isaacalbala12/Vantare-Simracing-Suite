package launcher

import (
	"context"
	"reflect"
	"time"
	"vantare/core/internal/guard"

	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/hubhost/shortcuts"
	"vantare/core/internal/ipc/files"
	engine "vantare/core/internal/launcher"
)

const (
	checkEvery  = 500 * time.Millisecond
	rescanEvery = 2 * time.Second
	// Mayor instante que admite Date en JavaScript.
	maxScanMs = 8_640_000_000_000_000
)

// ScanSummary son solo datos de cierre: los avisos pueden llevar rutas.
type ScanSummary struct {
	CompletedAtMs uint64 `json:"completedAtMs"`
	WarningCount  uint64 `json:"warningCount"`
}

func summarize(found *engine.Discovery, now time.Time) *ScanSummary {
	ms := now.UnixMilli()
	if ms < 0 || ms > maxScanMs {
		return nil
	}
	return &ScanSummary{uint64(ms), uint64(len(found.Warnings))}
}

type scanResult struct {
	revision string
	found    engine.Discovery
	summary  *ScanSummary
}

type scan struct {
	revision string
	cancel   context.CancelFunc
	result   chan scanResult // uno y se cierra; vacío si hubo pánico
}

// reader mantiene la disponibilidad de la revisión observada. El discovery va en
// una goroutine propia, como mucho una.
type reader struct {
	path     string
	now      func() time.Time
	discover func([]engine.App) engine.Discovery

	opened                bool
	found                 engine.Discovery
	scanned               string // "" = ninguna revisión
	scan                  *scan
	failed                int // discoveries seguidos sin resultado
	lastCheck, lastScan   time.Time
	lastView              *View
	completed, lastReport *ScanSummary
}

func systemDiscovery(apps []engine.App) engine.Discovery {
	return engine.Scan(apps, engine.SystemSources())
}

// initialize siembra la primera apertura sin pisar a quien escriba a la vez.
func initialize(path string) error {
	data, _, err := Open(path)
	if err != nil || data != nil {
		return err
	}
	document := engine.FreshInstall()
	bytes, err := document.Bytes()
	if err != nil {
		return module.ErrIO
	}
	err = files.Save(path, bytes, files.Observed(nil), files.DefaultOptions())
	if files.KindOf(err).IsConflict() {
		return nil
	}
	return saveError(err, module.ErrIO)
}

func (r *reader) open() ([]byte, engine.Document, error) {
	first := !r.opened
	r.opened = true
	data, document, err := Open(r.path)
	if first && err == nil && data == nil {
		if err := initialize(r.path); err != nil {
			// Una primera escritura fallida se reintenta.
			r.opened = false
			return nil, engine.Document{}, err
		}
		return Open(r.path)
	}
	return data, document, err
}

func (r *reader) start(revision string, apps []engine.App) {
	ctx, cancel := context.WithCancel(context.Background())
	s := &scan{revision: revision, cancel: cancel, result: make(chan scanResult, 1)}
	discover, now := r.discover, r.now
	guard.Go("discovery del Launcher", func() {
		defer close(s.result)
		if ctx.Err() != nil {
			return
		}
		found := discover(apps)
		if ctx.Err() == nil {
			s.result <- scanResult{revision, found, summarize(&found, now())}
		}
	})
	r.scan = s
}

func (r *reader) complete(result scanResult) {
	r.scanned, r.found, r.completed = result.revision, result.found, result.summary
}

func (r *reader) collect() {
	if r.scan == nil {
		return
	}
	select {
	case result, ok := <-r.scan.result:
		revision := r.scan.revision
		r.scan.cancel()
		r.scan = nil
		if ok {
			r.failed = 0
			r.complete(result)
		} else if r.failed++; r.failed > 1 {
			// Un solo relanzamiento: después se muestra como un escaneo con aviso.
			found := engine.Discovery{Warnings: []string{"el escaneo de programas ha fallado"}}
			r.complete(scanResult{revision, found, summarize(&found, r.now())})
		}
	default:
	}
}

func (r *reader) view() View {
	r.collect()
	data, document, err := r.open()
	if err != nil || data == nil {
		view := emptyView()
		view.Protected = true
		return view
	}
	if revision := Revision(data); r.scanned != revision && r.scan == nil {
		// La disponibilidad nunca pasa de una revisión a otra.
		r.found = engine.Discovery{}
		r.start(revision, document.Apps)
	}
	return project(data, &document, &r.found, shortcuts.ReadStatus(r.path, r.now()), r.scan != nil)
}

func (r *reader) discovered(revision string) *engine.Discovery {
	if r.scan != nil || r.scanned == "" || r.scanned != revision {
		return nil
	}
	return &r.found
}

func (r *reader) recent() bool {
	return !r.lastScan.IsZero() && r.now().Sub(r.lastScan) < rescanEvery
}

// rescan refresca la disponibilidad sin lanzar un segundo worker.
func (r *reader) rescan() {
	if !r.recent() {
		r.lastScan, r.scanned = r.now(), ""
	}
}

func (r *reader) scanNow() (View, error) {
	if r.scan != nil || r.recent() {
		return View{}, module.ErrBusy
	}
	r.lastScan, r.scanned = r.now(), ""
	return r.view(), nil
}

// changed es la vista nueva que debe ver un suscrito, o nil.
func (r *reader) changed(subscribed bool) *View {
	if !subscribed {
		r.lastCheck, r.lastView, r.lastReport = time.Time{}, nil, nil
		return nil
	}
	now := r.now()
	if !r.lastCheck.IsZero() && now.Sub(r.lastCheck) < checkEvery {
		return nil
	}
	r.lastCheck = now
	view := r.view()
	if r.lastView != nil && reflect.DeepEqual(*r.lastView, view) && reflect.DeepEqual(r.lastReport, r.completed) {
		return nil
	}
	r.lastReport, r.lastView = r.completed, &view
	return &view
}

// close cancela el discovery y espera a su goroutine.
func (r *reader) close() {
	if r.scan == nil {
		return
	}
	r.scan.cancel()
	for range r.scan.result {
	}
	r.scan = nil
}
