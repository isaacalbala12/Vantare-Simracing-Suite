package engineer

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"

	"vantare/core/internal/ipc"
	"vantare/core/internal/ipc/files"
	"vantare/core/internal/jsonx"
	"vantare/core/internal/launcher"
)

const (
	statusVersion = 2
	controlLimit  = 64 * 1024
	requestPoll   = 50 * time.Millisecond
)

// saveControl escribe solo si el archivo sigue como se leyó (nil: no existe).
func saveControl(path string, expected, data []byte) error {
	return files.Save(path, data, files.Observed(expected), files.Options{
		Limit: controlLimit, SiblingBase: strings.TrimSuffix(path, filepath.Ext(path)) + ".json",
	})
}

// settingsDocument sondea engineer-2.json y, mientras no exista, engineer.json
// (v1), que nunca escribe. Un JSON roto o un archivo retirado conserva lo último
// válido y se reintenta.
type settingsDocument struct {
	path     string // el v1
	data     []byte // del documento en uso
	v2       bool   // ya se leyó un v2: no se vuelve al v1
	stamp    time.Time
	loaded   bool
	checked  time.Time
	err      error
	settings ipc.EngineerSettings2
}

func modified(path string) time.Time {
	info, err := os.Stat(path)
	if err != nil {
		return time.Time{}
	}
	return info.ModTime()
}

// poll relee al cambiar el mtime y, sin cambio, comprueba los bytes cada segundo.
func (d *settingsDocument) poll(now time.Time) error {
	stamp := modified(ipc.EngineerSettings2Path(d.path))
	if stamp.IsZero() {
		stamp = modified(d.path)
	}
	if d.loaded && stamp.Equal(d.stamp) && !d.checked.IsZero() && now.Sub(d.checked) < time.Second {
		return d.err
	}
	d.checked, d.stamp = now, stamp
	d.err = d.read()
	return d.err
}

func (d *settingsDocument) read() error {
	path := ipc.EngineerSettings2Path(d.path)
	data, err := files.ReadOptional(path, controlLimit)
	if err != nil {
		return err
	}
	v2 := data != nil || d.v2
	if !v2 {
		path = d.path
		if data, err = files.ReadOptional(path, controlLimit); err != nil {
			return err
		}
	}
	if d.loaded && v2 == d.v2 && (data == nil) == (d.data == nil) && bytes.Equal(data, d.data) {
		return nil
	}
	settings := d.settings
	switch {
	case data == nil:
		if v2 || d.data != nil {
			return fmt.Errorf("%s desaparecido", filepath.Base(path))
		}
	case v2:
		if err := json.Unmarshal(data, &settings); err != nil {
			return err
		}
		if err := settings.Validate(); err != nil {
			return err
		}
	default:
		var v1 ipc.EngineerSettings
		if err := json.Unmarshal(data, &v1); err != nil {
			return err
		}
		if err := v1.Validate(); err != nil {
			return err
		}
		settings = v1.V2()
	}
	d.settings, d.data, d.loaded, d.v2 = settings, data, true, v2
	return nil
}

type stamp struct {
	dir, name string
	modified  time.Time
	size      int64
}

// Local aplica los ajustes y publica engineer-status.json; un fallo local no
// detiene al consumidor.
type Local struct {
	document      settingsDocument
	path          string
	save          func(data []byte) error
	published     []byte
	last          report // de lo que salió published: igual, no se vuelve a montar
	packs         Packs
	scanAt        time.Time
	status        ipc.EngineerStatus
	settingsError string
	publishError  string
	heartbeatAt   time.Time
	heartbeatMs   uint64
	requests      <-chan request // nil sin Background: no hay buzón
	lastRequest   string
	mute          muteKey
}

// report es todo lo que sale en engineer-status.json.
type report struct {
	status  ipc.EngineerStatus
	runtime ipc.EngineerRuntimeStatus
}

// NewLocal usa settings mientras no exista el documento.
func NewLocal(path string, settings ipc.EngineerSettings2, clips string) *Local {
	packs := NewPacks(clips)
	l := &Local{
		document: settingsDocument{path: path, settings: settings},
		path:     filepath.Join(filepath.Dir(path), "engineer-status.json"),
		packs:    packs,
		status: ipc.EngineerStatus{Version: 1, Active: true, PID: uint32(os.Getpid()), Settings: settings, Assets: packs.Complete,
			Mute: ipc.EngineerMute{State: ipc.MuteKeyNone}},
	}
	l.save = func(data []byte) error {
		previous, err := files.ReadOptional(l.path, controlLimit)
		if err != nil {
			return err
		}
		return saveControl(l.path, previous, data)
	}
	return l
}

// Background escribe el estado aparte: un disco lento no frena la radio ni se
// come el plazo de cierre. stop espera, con tope, a que salga lo último.
func (l *Local) Background() (stop func()) {
	write := l.save
	writer := launcher.NewWriter(func(data []byte) {
		if err := write(data); err != nil {
			fmt.Fprintf(os.Stderr, "estado local Engineer: %v\n", err)
		}
	})
	l.save = func(data []byte) error { writer.Put(data); return nil }
	requests, stopRequests := watchRequests(filepath.Join(filepath.Dir(l.path), "engineer-request.json"), requestPoll)
	l.requests = requests
	return func() {
		stopRequests()
		if !writer.Close(time.Now().Add(launcher.WriterClose)) {
			fmt.Fprintln(os.Stderr, "estado local Engineer: sin escribir al cerrar")
		}
	}
}

// Poll aplica y confirma ajustes en el mismo hilo que selecciona la radio.
func (l *Local) Poll(radio *Radio, output io.Writer) error {
	now := time.Now()
	err := l.document.poll(now)
	changed := false
	if err == nil {
		changed, err = radio.Configure(l.document.settings)
	}
	l.settingsError = ""
	if err != nil {
		l.settingsError = fmt.Sprintf("ajustes: %v", err)
	} else {
		l.status.Settings = l.document.settings
		if changed {
			if err := clearOutput(output); err != nil {
				return err
			}
		}
	}
	if l.scanAt.IsZero() || now.Sub(l.scanAt) >= time.Second {
		l.packs.Scan()
		l.scanAt = now
	}
	return nil
}

// Serve atiende lo que haya llegado al buzón, sin esperar; granted es la
// concesión vigente y now el reloj de la radio. La contestación sale en Publish.
func (l *Local) Serve(radio *Radio, granted bool, now time.Duration) {
	select {
	case r := <-l.requests:
		l.answer(radio, r, granted, now, time.Now())
	default:
	}
}

func (l *Local) answer(radio *Radio, r request, granted bool, now time.Duration, wall time.Time) {
	if r.ID == l.lastRequest {
		return // repetida: ya está contestada
	}
	l.lastRequest = r.ID
	var result ipc.PreviewResult
	switch age := wall.Sub(r.at); {
	case age > requestAge || age < -requestAge:
		result = ipc.PreviewOld
	case !granted:
		result = ipc.PreviewNoAccess
	default:
		result = radio.Preview(r.Intent, now)
	}
	l.status.Request = &ipc.EngineerAnswer{ID: r.ID, Result: result}
}

// Packs dice qué idiomas tienen su voz completa y de qué carpeta suena cada uno.
// La radio y el Hub preguntan aquí, así que miran lo mismo: la voz del usuario
// manda si está completa; si no, suena la que viene con el programa.
type Packs struct {
	clips     string
	installed string // voz instalada; "" si clips no es la carpeta del producto
	stamps    []stamp
	chosen    [len(localeCodes)]string
	retry     bool            // el último Scan tropezó con un fallo pasajero: hay que repetir
	Complete  map[string]bool // por código de idioma, con los cuatro
}

func NewPacks(clips string) Packs {
	p := Packs{clips: clips, Complete: map[string]bool{}}
	// Una carpeta pedida a mano (-clips) no se sustituye por otra.
	if clips != "" && clips == DefaultCacheRoot() {
		p.installed = installedVoiceRoot()
	}
	for locale, code := range localeCodes {
		p.chosen[locale], p.Complete[code] = clips, false
	}
	return p
}

// Root es la carpeta de la que suena un idioma según el último Scan.
func (p *Packs) Root(locale Locale) string { return p.chosen[locale] }

// Scan valida los packs solo cuando cambian sus archivos, no cada segundo en pista.
func (p *Packs) Scan() {
	var stamps []stamp
	for _, root := range []string{p.clips, p.installed} {
		if root == "" {
			continue
		}
		// Listar las carpetas son cinco llamadas; preguntar por cada archivo, 170.
		for _, dir := range append([]string{"."}, localeCodes[:]...) {
			folder := filepath.Join(root, dir)
			entries, _ := os.ReadDir(folder) // sin carpeta no hay clips
			for _, entry := range entries {
				if info, err := entry.Info(); err == nil && !info.IsDir() {
					stamps = append(stamps, stamp{folder, info.Name(), info.ModTime(), info.Size()})
				}
			}
		}
	}
	if !p.retry && slices.Equal(p.stamps, stamps) {
		return
	}
	p.stamps, p.retry = stamps, false
	for locale, code := range localeCodes {
		root := p.clips
		ok, passing := completeVoice(root, Locale(locale))
		p.retry = p.retry || passing
		if !ok && isDir(p.installed) {
			root = p.installed
			ok, passing = completeVoice(root, Locale(locale))
			p.retry = p.retry || passing
		}
		p.chosen[locale], p.Complete[code] = root, ok
	}
}

// completeVoice dice si están todos los avisos y variantes, y se pueden sonar.
// passing avisa de que no se ha podido mirar (archivo ocupado o sin leer): no es
// una respuesta que guardar.
func completeVoice(root string, locale Locale) (complete, passing bool) {
	if root == "" {
		return false, false
	}
	for _, intent := range Intents {
		for variant := uint8(1); variant <= Variants; variant++ {
			if _, err := clipLength(root, locale, intent, variant); err != nil {
				var clip clipError
				return false, !errors.As(err, &clip) && !errors.Is(err, fs.ErrNotExist)
			}
		}
	}
	return true, false
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return path != "" && err == nil && info.IsDir()
}

// Publish escribe el estado v2 solo si cambió; el heartbeat avanza cada segundo.
func (l *Local) Publish(radio *Radio, active bool, runtimeError string) {
	l.publishAt(radio, active, runtimeError, time.Now(), nowMs())
}

func (l *Local) publishAt(radio *Radio, active bool, runtimeError string, now time.Time, wallMs uint64) {
	l.status.Active = active
	l.status.LastMessage = radio.LastMessage()
	var failures []string
	for _, failure := range []string{l.settingsError, runtimeError, radio.VoiceError()} {
		if failure != "" {
			failures = append(failures, failure)
		}
	}
	l.status.Error = nil
	if len(failures) > 0 {
		joined := strings.Join(failures, " · ")
		l.status.Error = &joined
	}
	message := ""
	if err := l.write(radio, active, now, wallMs); err != nil {
		message = err.Error()
	}
	if message != l.publishError {
		if message != "" {
			fmt.Fprintf(os.Stderr, "estado local Engineer: %s\n", message)
		}
		l.publishError = message
	}
}

func (l *Local) write(radio *Radio, active bool, now time.Time, wallMs uint64) error {
	if l.heartbeatAt.IsZero() || now.Sub(l.heartbeatAt) >= time.Second {
		l.heartbeatMs, l.heartbeatAt = wallMs, now
	}
	runtime := radio.Status(l.heartbeatMs, l.status.Assets)
	if !active {
		runtime.Connection, runtime.TelemetryPlayerAvailable = ipc.EngineerConnectionDisconnected, false
	}
	next := report{l.status, runtime}
	if l.published != nil && reflect.DeepEqual(next, l.last) {
		return nil
	}
	data, err := reportBytes(l.status, runtime)
	if err != nil {
		return err
	}
	if !bytes.Equal(data, l.published) {
		if err := l.save(data); err != nil {
			return err
		}
	}
	next.status.Assets = maps.Clone(next.status.Assets) // el resto no se modifica: se sustituye
	l.published, l.last = data, next
	return nil
}

func object(v any) (map[string]any, error) {
	data, err := jsonx.Marshal(v)
	if err != nil {
		return nil, err
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var result map[string]any
	return result, decoder.Decode(&result)
}

// reportBytes es el informe v2: el estado v1 ampliado con `runtime`, con las
// claves ordenadas como el Value de serde_json.
func reportBytes(status ipc.EngineerStatus, runtime ipc.EngineerRuntimeStatus) ([]byte, error) {
	report, err := object(status)
	if err != nil {
		return nil, err
	}
	extension, err := object(runtime)
	if err != nil {
		return nil, err
	}
	voice, ok := extension["voice"].(map[string]any)
	if !ok {
		return nil, errors.New("estado de voz ausente")
	}
	voice["synthesis"], voice["voice_input"] = "unavailable", "unavailable"
	report["version"], report["runtime"] = statusVersion, extension
	compact, err := jsonx.Marshal(report)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	err = json.Indent(&out, compact, "", "  ")
	return out.Bytes(), err
}
