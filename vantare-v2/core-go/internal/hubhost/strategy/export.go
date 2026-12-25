package strategy

// El plan como texto para copiar y como hoja de cálculo (CSV). Un solo informe y
// dos escrituras, para que digan lo mismo. La ruta del CSV solo la trae un
// ticket del proceso principal.

import (
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/sys/windows"

	"vantare/core/internal/hubhost/localtime"
	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/ipc/files"
	"vantare/core/internal/jsonx"
	core "vantare/core/internal/strategy"
)

const (
	exportLimit  = 64 * 1024
	footer       = "Hecho con Vantare"
	pinnedMark   = " (fijado a mano)"
	fallbackName = "Plan de estrategia.csv"
	stemLimit    = 120
)

// origin es qué plan se ofrece; nil es la propuesta sin aceptar.
type origin struct {
	at          string
	state       string
	unreachable *unreachable
}

// source es todo lo que lee la exportación.
type source struct {
	accepted       *origin
	race, strategy string
	entries        *ComputeForm
	result         *calculationView
}

type load struct{ fuel, energy float64 }

// row es un tramo (stop false) o una parada.
type row struct {
	stop         bool
	number       int
	from, to     uint32
	pilot        string
	lap          uint32
	fuel, energy float64
	newTyres     bool
	service      pitService
	seconds      float64
	pinned       pinned
}

type report struct {
	status                         string
	notices                        []string
	race, strategy, track, class   string
	raceMinutes                    *float64
	guarantee                      []string
	laps, stops                    uint32
	seconds                        float64
	leftLaps                       *float64
	askedLaps                      float64
	start, finish                  load
	rows                           []row
	tank, fuelPerLap, energyPerLap *float64
	pace                           float64
	service                        pitService // vacío: no se sabe
}

func parsed(text string) *float64 {
	v, ok := finiteNumber(strings.TrimSpace(text))
	if !ok {
		return nil
	}
	return &v
}

// figure escribe «78», «2,316», «0,5»: hasta tres decimales y coma.
func figure(v float64) string {
	text := strings.TrimRight(strconv.FormatFloat(v, 'f', 3, 64), "0")
	text = strings.TrimSuffix(text, ".")
	if text == "-0" {
		text = "0"
	}
	return strings.Replace(text, ".", ",", 1)
}

// lapsFigure escribe vueltas con dos decimales, como la pantalla.
func lapsFigure(v float64) string {
	return strings.Replace(strconv.FormatFloat(v, 'f', 2, 64), ".", ",", 1)
}

// scaled es v por factor redondeado, saturando como `as u64`.
func scaled(v, factor float64) uint64 {
	n := math.Round(math.Max(v, 0) * factor)
	switch {
	case math.IsNaN(n):
		return 0
	case n >= math.MaxUint64:
		return math.MaxUint64
	}
	return uint64(n)
}

func clock(seconds float64) string {
	whole := scaled(seconds, 1)
	return fmt.Sprintf("%d:%02d:%02d", whole/3600, whole%3600/60, whole%60)
}

func stopTime(seconds float64) string {
	tenths := scaled(seconds, 10)
	return fmt.Sprintf("%d:%02d,%d", tenths/600, tenths%600/10, tenths%10)
}

func lapTime(seconds float64) string {
	millis := scaled(seconds, 1000)
	return fmt.Sprintf("%d:%02d,%03d", millis/60_000, millis%60_000/1000, millis%1000)
}

// date escribe la fecha de aceptación en la zona de la persona.
func date(at string, zone localtime.Zone) (string, bool) {
	if len(at) > 19 && at[17:19] == "60" { // segundo intercalar: mismo minuto
		at = at[:17] + "59" + at[19:]
	}
	moment, err := jsonx.ParseRFC3339(at)
	if err != nil {
		return "", false
	}
	return zone.Wall(moment.UnixMilli()).Format("02/01/2006 15:04"), true
}

func stepWords(steps *serviceSteps) string {
	var parts []string
	if n := steps.FuelLiters; n != nil {
		parts = append(parts, fmt.Sprintf("de %[1]s L en %[1]s L", figure(n.float())))
	}
	if n := steps.VEPercent; n != nil {
		parts = append(parts, fmt.Sprintf("de %[1]s %% en %[1]s %%", figure(n.float())))
	}
	return strings.Join(parts, " y ")
}

func guaranteeLines(result *calculationView) []string {
	if result.Certificate == nil {
		return nil
	}
	steps := stepWords(&result.Steps)
	switch *result.Certificate {
	case certProven:
		if !result.Degraded {
			if steps == "" {
				return []string{"Comprobado: es el plan más rápido con estos datos"}
			}
			return []string{"Comprobado: es el plan más rápido con estos datos (" + steps + ")"}
		}
		second := "Es el plan más rápido con el paso de carga que ha usado el cálculo; con el que pediste podría haber uno algo más rápido"
		if steps != "" {
			second = "Es el plan más rápido cargando " + steps + "; con el paso que pediste podría haber uno algo más rápido"
		}
		return []string{"El paso de carga es más grueso que el que pediste", second}
	case certNotProven:
		lines := []string{"SIN GARANTÍA: plan válido, pero no se ha comprobado que sea el más rápido",
			"La búsqueda se detuvo antes de poder comprobarlo"}
		if result.Reason != nil && *result.Reason == reasonFineGrid {
			lines[1] = "Con pasos de carga tan finos no se pudo completar el cálculo; prueba con pasos más gruesos"
		}
		if result.Reason != nil && *result.Reason == reasonChosenStops {
			lines[1] = "El número de paradas se eligió a mano al comparar planes"
		}
		if result.Degraded {
			line := "El paso de carga es más grueso que el que pediste"
			if steps != "" {
				line += ": " + steps
			}
			lines = append(lines, line)
		}
		return lines
	}
	return nil
}

func unreachableSentence(u *unreachable) string {
	cause := "no se ha podido comprobar que llegue a meta"
	switch u.Cause {
	case causeResource:
		cause = "se queda sin combustible, energía o neumáticos antes de meta"
		if u.FailLap != nil {
			cause = fmt.Sprintf("se queda sin combustible, energía o neumáticos en la vuelta %d", *u.FailLap)
		}
	case causeReserve:
		cause = "termina sin la reserva de combustible que pediste"
	case causeSchedule:
		cause = "el calendario ya no cubre las vueltas de la carrera"
	}
	return "Con los datos nuevos este plan NO llega a meta: " + cause
}

const staleNotice = "AVISO: los datos de la carrera han cambiado desde que se aceptó este plan"

// reportOf es el informe de un plan; false si no hay nada que escribir.
func reportOf(src *source, zone localtime.Zone) (*report, bool) {
	m, t := src.result.Metrics, src.result.Timeline
	guarantee := guaranteeLines(src.result)
	if m == nil || t == nil || guarantee == nil {
		return nil, false
	}
	r := &report{status: "PROPUESTA SIN ACEPTAR", guarantee: guarantee}
	if a := src.accepted; a != nil {
		at, ok := date(a.at, zone)
		if !ok {
			return nil, false
		}
		r.status = "PLAN ACEPTADO · " + at
		switch a.state {
		case acceptedStale:
			r.status += " · DESACTUALIZADO"
			r.notices = []string{staleNotice,
				"Con los datos nuevos el plan todavía llega a meta, pero puede que ya no sea el más rápido"}
		case acceptedUnreachable:
			r.status += " · DESACTUALIZADO · NO LLEGA A META"
			second := "Con los datos nuevos este plan NO llega a meta"
			if a.unreachable != nil {
				second = unreachableSentence(a.unreachable)
			}
			r.notices = []string{staleNotice, second}
		}
	}
	inputs, fields := &src.entries.Inputs, &src.entries.Fields
	for i, s := range t.Stints {
		r.rows = append(r.rows, row{number: i + 1, from: s.FromLap, to: s.ToLap, pilot: t.Pilot})
		if i < len(t.Pits) {
			p := &t.Pits[i]
			r.rows = append(r.rows, row{stop: true, number: i + 1, lap: p.Lap, fuel: p.FuelLiters.float(),
				energy: p.VEPercent.float(), newTyres: p.ChangeTyres, service: p.Service,
				seconds: p.PitSeconds.float(), pinned: p.Pinned})
		}
	}
	r.race, r.strategy, r.track, r.class = src.race, src.strategy, fields.Track, fields.Class
	r.raceMinutes = parsed(fields.DurationMinutes)
	r.laps, r.stops, r.seconds = m.Laps, m.PitCount, m.TotalSeconds.float()
	if m.FuelReserveRealLaps != nil {
		left := m.FuelReserveRealLaps.float()
		r.leftLaps = &left
	}
	r.askedLaps = m.FuelReserveRequiredLaps.float()
	r.start = load{t.FuelStartLiters.float(), t.VEStartPercent.float()}
	r.finish = load{t.FuelFinishLiters.float(), t.VEFinishPercent.float()}
	r.tank, r.fuelPerLap, r.energyPerLap = parsed(fields.FuelCapacityLiters), parsed(inputs.FuelPerLapLiters), parsed(inputs.VEPerLapPercent)
	r.pace = t.BasePaceSeconds.float()
	if s := pitService(inputs.ServiceMode); s == serviceParallel || s == serviceSequential {
		r.service = s
	}
	return r, true
}

func serviceWords(s pitService) string {
	if s == serviceParallel {
		return "a la vez"
	}
	return "uno tras otro"
}

func stopsWords(n uint32) string {
	switch n {
	case 0:
		return "sin paradas"
	case 1:
		return "1 parada"
	}
	return fmt.Sprintf("%d paradas", n)
}

func loadWords(l load) string {
	var parts []string
	if l.fuel > 0 {
		parts = append(parts, figure(l.fuel)+" L")
	}
	if l.energy > 0 {
		parts = append(parts, figure(l.energy)+" %")
	}
	return strings.Join(parts, " · ")
}

// stopWords es lo que la parada le hace al coche.
func stopWords(r *row) string {
	mark := func(fixed bool) string {
		if fixed {
			return pinnedMark
		}
		return ""
	}
	parts := []string{fmt.Sprintf("Parada %d", r.number), fmt.Sprintf("vuelta %d", r.lap)}
	loaded := len(parts)
	if r.fuel > 0 || r.pinned.FuelLiters {
		parts = append(parts, "+"+figure(r.fuel)+" L"+mark(r.pinned.FuelLiters))
	}
	if r.energy > 0 || r.pinned.VEPercent {
		parts = append(parts, "+"+figure(r.energy)+" %"+mark(r.pinned.VEPercent))
	}
	if len(parts) == loaded {
		parts = append(parts, "sin carga")
	}
	tyres := "mismas ruedas"
	if r.newTyres {
		tyres = "ruedas nuevas"
	}
	parts = append(parts, tyres+mark(r.pinned.ChangeTyres), serviceWords(r.service), stopTime(r.seconds)+" en boxes")
	return strings.Join(parts, " · ")
}

func pitLaps(from, to uint32) string {
	count := int64(to) - int64(from) + 1
	if to < from {
		count = 1
	}
	word := "vueltas"
	if count == 1 {
		word = "vuelta"
	}
	return fmt.Sprintf("vueltas %d–%d (%d %s)", from, to, count, word)
}

// scrub cambia por espacios lo que hace leer una línea en otro orden o la corta.
func scrub(text string) string {
	return strings.Map(func(c rune) rune {
		if misleading(c) {
			return ' '
		}
		return c
	}, text)
}

// oneLine deja un texto de la persona en una línea.
func oneLine(text string) string {
	return strings.Map(func(c rune) rune {
		if unicode.IsControl(c) {
			return ' '
		}
		return c
	}, scrub(text))
}

// text son las líneas para copiar. Cada una empieza por una palabra fija, nunca
// por un texto de la persona: pegada en una hoja, un `=` sería una fórmula.
func (r *report) text() string {
	lines := []string{r.status}
	lines = append(lines, r.notices...)
	lines = append(lines, fmt.Sprintf("Carrera: %s · Estrategia: %s", oneLine(r.race), oneLine(r.strategy)))
	var place []string
	if r.track != "" {
		place = append(place, "Circuito: "+oneLine(r.track))
	}
	if r.class != "" {
		place = append(place, "Clase: "+oneLine(r.class))
	}
	if len(place) > 0 {
		lines = append(lines, strings.Join(place, " · "))
	}
	minutes := ""
	if r.raceMinutes != nil {
		minutes = figure(*r.raceMinutes) + " min · "
	}
	reserve := "reserva pedida " + lapsFigure(r.askedLaps) + " v"
	if r.leftLaps != nil {
		reserve = fmt.Sprintf("sobra %s v al final (pediste %s v)", lapsFigure(*r.leftLaps), lapsFigure(r.askedLaps))
	}
	lines = append(lines, fmt.Sprintf("Carrera de %s%d vueltas", minutes, r.laps),
		fmt.Sprintf("Duración del plan %s · %s · %s", clock(r.seconds), stopsWords(r.stops), reserve))
	lines = append(lines, r.guarantee...)
	lines = append(lines, "", "Salida con "+loadWords(r.start))
	for i := range r.rows {
		if row := &r.rows[i]; row.stop {
			lines = append(lines, stopWords(row))
		} else {
			lines = append(lines, fmt.Sprintf("Stint %d · %s · %s", row.number, pitLaps(row.from, row.to), oneLine(row.pilot)))
		}
	}
	lines = append(lines, "Llegada con "+loadWords(r.finish), "")
	var data []string
	if r.tank != nil {
		data = append(data, "depósito "+figure(*r.tank)+" L")
	}
	if r.fuelPerLap != nil {
		data = append(data, "consumo "+figure(*r.fuelPerLap)+" L/v")
	}
	if r.energyPerLap != nil && *r.energyPerLap > 0 {
		data = append(data, "energía "+figure(*r.energyPerLap)+" %/v")
	}
	data = append(data, "ritmo "+lapTime(r.pace))
	if r.service != "" {
		data = append(data, "servicio "+serviceWords(r.service))
	}
	lines = append(lines, "Datos: "+strings.Join(data, " · "), footer)
	return strings.Join(lines, "\n")
}

// cell es un texto (nuestro o de la persona), un número escrito aquí o nada.
type cell struct {
	value  string
	number bool
}

func textCell(v string) cell           { return cell{value: scrub(v)} }
func numberCell(v float64) cell        { return cell{figure(v), true} }
func countCell(v uint64) cell          { return cell{strconv.FormatUint(v, 10), true} }
func pair(label string, v cell) string { return csvLine(textCell(label), v) }

// neutralized antepone un apóstrofo a lo que una hoja ejecutaría, también detrás
// de cualquier separador de lista, por si el lector ignora las comillas.
func neutralized(text string) string {
	out := make([]byte, 0, len(text)+1)
	// dónde empezó la celda en curso y si solo lleva blancos
	begin, blank, previous := 0, true, ' '
	for _, c := range text {
		// el salto de un CRLF es el mismo, no otra celda
		if blank && strings.ContainsRune("=+-@\t\r\n", c) && !(previous == '\r' && c == '\n') {
			out = append(out[:begin], append([]byte{'\''}, out[begin:]...)...)
			blank = false
		}
		out = utf8.AppendRune(out, c)
		if strings.ContainsRune(",;\t\r\n", c) {
			begin, blank = len(out), true
		} else if c != ' ' && c != 0xa0 {
			blank = false
		}
		previous = c
	}
	return string(out)
}

// csvLine escribe los campos separados por `;`, entre comillas si llevan un
// separador de cualquier región, comillas o un salto.
func csvLine(cells ...cell) string {
	fields := make([]string, len(cells))
	for i, c := range cells {
		text := c.value
		if !c.number && text != "" {
			text = neutralized(text)
			if strings.ContainsAny(text, ";,\t\"\r\n") {
				text = `"` + strings.ReplaceAll(text, `"`, `""`) + `"`
			}
		}
		fields[i] = text
	}
	return strings.Join(fields, ";")
}

func originWords(p pinned) string {
	var fixed []string
	if p.FuelLiters {
		fixed = append(fixed, "combustible")
	}
	if p.VEPercent {
		fixed = append(fixed, "energía")
	}
	if p.ChangeTyres {
		fixed = append(fixed, "neumáticos")
	}
	if len(fixed) == 0 {
		return "Automático"
	}
	return "Fijado a mano: " + strings.Join(fixed, ", ")
}

// csv es UTF-8 con BOM, `;`, coma decimal y CRLF: se abre tal cual en español.
func (r *report) csv() []byte {
	lines := []string{pair("Estado", textCell(r.status))}
	add := func(label string, v cell) { lines = append(lines, pair(label, v)) }
	for _, notice := range r.notices {
		add("Aviso", textCell(notice))
	}
	add("Carrera", textCell(r.race))
	add("Estrategia", textCell(r.strategy))
	add("Circuito", textCell(r.track))
	add("Clase", textCell(r.class))
	if r.raceMinutes != nil {
		add("Duración de la carrera (min)", numberCell(*r.raceMinutes))
	}
	for _, g := range r.guarantee {
		add("Garantía", textCell(g))
	}
	add("Duración del plan", textCell(clock(r.seconds)))
	add("Vueltas", countCell(uint64(r.laps)))
	add("Paradas", countCell(uint64(r.stops)))
	if r.leftLaps != nil {
		add("Sobra al final (vueltas)", cell{lapsFigure(*r.leftLaps), true})
	}
	add("Reserva pedida (vueltas)", cell{lapsFigure(r.askedLaps), true})
	add("Combustible de salida (L)", numberCell(r.start.fuel))
	add("Energía de salida (%)", numberCell(r.start.energy))
	add("Combustible de llegada (L)", numberCell(r.finish.fuel))
	add("Energía de llegada (%)", numberCell(r.finish.energy))

	lines = append(lines, "", csvLine(textCell("Tipo"), textCell("Número"), textCell("Vuelta desde"),
		textCell("Vuelta hasta"), textCell("Vueltas"), textCell("Piloto"), textCell("Combustible (L)"),
		textCell("Energía (%)"), textCell("Neumáticos"), textCell("Servicio"), textCell("Tiempo en boxes (s)"),
		textCell("Origen")))
	for _, row := range r.rows {
		var empty cell
		if !row.stop {
			count := uint64(1)
			if row.to >= row.from {
				count = uint64(row.to-row.from) + 1
			}
			lines = append(lines, csvLine(textCell("Stint"), countCell(uint64(row.number)), countCell(uint64(row.from)),
				countCell(uint64(row.to)), countCell(count), textCell(row.pilot),
				empty, empty, empty, empty, empty, empty))
			continue
		}
		tyres := "Los mismos"
		if row.newTyres {
			tyres = "Nuevos"
		}
		lines = append(lines, csvLine(textCell("Parada"), countCell(uint64(row.number)), countCell(uint64(row.lap)),
			countCell(uint64(row.lap)), empty, empty, numberCell(row.fuel), numberCell(row.energy),
			textCell(tyres), textCell(serviceWords(row.service)), numberCell(row.seconds),
			textCell(originWords(row.pinned))))
	}

	lines = append(lines, "")
	if r.tank != nil {
		add("Depósito (L)", numberCell(*r.tank))
	}
	if r.fuelPerLap != nil {
		add("Consumo (L por vuelta)", numberCell(*r.fuelPerLap))
	}
	if r.energyPerLap != nil && *r.energyPerLap > 0 {
		add("Energía (% por vuelta)", numberCell(*r.energyPerLap))
	}
	add("Ritmo (s por vuelta)", numberCell(r.pace))
	if r.service != "" {
		add("Servicio en la parada", textCell(serviceWords(r.service)))
	}
	lines = append(lines, footer)
	return []byte("\ufeff" + strings.Join(lines, "\r\n") + "\r\n")
}

// suggestedName es la carrera y la estrategia sin nada que un nombre de archivo
// no admita: ni un dispositivo ni un nombre que se rechazaría.
func suggestedName(race, strategyName string) string {
	clean := func(text string) string {
		text = strings.Map(func(c rune) rune {
			if unicode.IsControl(c) || invisible(c) || strings.ContainsRune(`<>:"/\|?*`, c) {
				return ' '
			}
			return c
		}, text)
		return strings.Trim(strings.Join(strings.Fields(text), " "), " .")
	}
	var parts []string
	for _, part := range []string{clean(race), clean(strategyName)} {
		if part != "" {
			parts = append(parts, part)
		}
	}
	stem := strings.Join(parts, " - ")
	if len(stem) > stemLimit {
		end := stemLimit
		for !utf8.RuneStart(stem[end]) {
			end--
		}
		stem = stem[:end]
	}
	stem = strings.Trim(stem, " .")
	if stem == "" {
		return fallbackName
	}
	if deviceName(stem) {
		stem = "Plan " + stem
	}
	if name := stem + ".csv"; validName(name) {
		return name
	}
	return fallbackName
}

// heldWithoutDelete distingue un programa que tiene el archivo abierto sin
// compartir el borrado de un permiso que lo prohíbe: abrirlo para DELETE solo
// falla por compartición en el primer caso y no cambia nada.
func heldWithoutDelete(target string) bool {
	name, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return false
	}
	handle, err := windows.CreateFile(name, windows.DELETE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err == nil {
		_ = windows.CloseHandle(handle)
		return false
	}
	return errors.Is(err, windows.ERROR_SHARING_VIOLATION) || errors.Is(err, windows.ERROR_LOCK_VIOLATION)
}

func exportError(err error, replacing string) error {
	if errors.Is(err, windows.ERROR_SHARING_VIOLATION) || errors.Is(err, windows.ERROR_LOCK_VIOLATION) ||
		errors.Is(err, windows.ERROR_ACCESS_DENIED) && replacing != "" && heldWithoutDelete(replacing) {
		return errFileInUse
	}
	return errFileUnavailable
}

var temporaries atomic.Uint32

var errNotPlainFile = errors.New("strategy: el destino ya no es un archivo corriente")

// writeAtomic escribe al lado y renombra encima: el destino tiene los bytes
// viejos o los nuevos, nunca la mitad, y no queda nada si falla. Un CSV que
// existe se reemplaza; una carpeta, un enlace o uno de solo lectura, no.
func writeAtomic(path string, data []byte) error {
	return writeThrough(path, data,
		func(file *os.File, data []byte) error {
			if _, err := file.Write(data); err != nil {
				return err
			}
			return file.Sync()
		},
		publishFile)
}

// publishFile vuelve a mirar el destino justo antes de renombrar.
func publishFile(temporary, target string) error {
	if info, err := os.Lstat(target); !direct(target) || err == nil && !files.Ordinary(target, info) {
		return errNotPlainFile
	}
	return os.Rename(temporary, target)
}

// writeThrough es writeAtomic con los dos pasos que pueden fallar a medias como
// parámetros, para probarlos.
func writeThrough(path string, data []byte, put func(*os.File, []byte) error, publish func(string, string) error) (failed error) {
	if !direct(path) || !isDir(filepath.Dir(path)) {
		return errFileUnavailable
	}
	replacing := ""
	switch info, err := os.Lstat(path); {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil || !files.Ordinary(path, info) || info.Mode().Perm()&0o200 == 0:
		return errFileUnavailable
	default:
		replacing = path
	}
	// Nombre corto y propio: no depende del largo del destino.
	temporary := filepath.Join(filepath.Dir(path), fmt.Sprintf(".vantare-%d-%d-%d.tmp",
		os.Getpid(), time.Now().Nanosecond(), temporaries.Add(1)))
	file, err := os.OpenFile(temporary, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o666)
	if err != nil {
		return exportError(err, "")
	}
	// Se cierra y se borra pase lo que pase; tras renombrar ya no hay nada.
	defer func() {
		_ = file.Close()
		_ = os.Remove(temporary)
	}()
	if err := put(file, data); err != nil {
		return exportError(err, replacing)
	}
	if err := file.Close(); err != nil {
		return exportError(err, replacing)
	}
	if err := publish(temporary, path); err != nil {
		return exportError(err, replacing)
	}
	return nil
}

// reportFor es el informe del plan pedido, tras comprobar sesión y revisión. Por
// orden: sin documento o variante activa, otro computeId, calculando, edición
// pendiente y sin plan.
func (s *state) reportFor(revision string, target *exportTarget) (*report, error) {
	if err := s.requireRevision(revision); err != nil {
		return nil, err
	}
	return s.report(target)
}

func (s *state) report(target *exportTarget) (*report, error) {
	if s.doc == nil {
		return nil, errNothingToExport
	}
	event, variant, ok := activeIndices(s.doc)
	if !ok {
		return nil, errNothingToExport
	}
	current := core.ReadManualEvent(s.doc, event, variant)
	src := source{race: current.Name, strategy: current.VariantName}
	if target.ComputeID != nil {
		if !s.calc.names(*target.ComputeID) {
			return nil, s.conflict()
		}
		switch s.calc.view.State {
		case planCalculating:
			return nil, module.ErrBusy
		case planEdited:
			return nil, errEditPending
		case planCalculated, planPartial:
		default:
			return nil, errNothingToExport
		}
		src.result, src.entries = s.calc.view.Result, readForm(&current)
	} else {
		active := s.accepted.active
		if active == nil {
			return nil, errNothingToExport
		}
		kept := active.view(false, nil)
		src.accepted = &origin{kept.AcceptedAt, kept.State, kept.Unreachable}
		src.entries, src.result = &active.plan.Entries, &active.plan.Result
	}
	if src.result == nil || src.entries == nil {
		return nil, errNothingToExport
	}
	out, ok := reportOf(&src, localtime.System)
	if !ok {
		return nil, errNothingToExport
	}
	return out, nil
}

// acceptedStamp identifica el plan aceptado que se pidió; nil con una propuesta.
func (s *state) acceptedStamp(target *exportTarget) *string {
	if target.ComputeID != nil || s.accepted.active == nil {
		return nil
	}
	return &s.accepted.active.plan.AcceptedAt
}

// exportAsText es strategy.export: no cambia nada.
func (s *state) exportAsText(revision string, target *exportTarget) (exportText, error) {
	r, err := s.reportFor(revision, target)
	if err != nil {
		return exportText{}, err
	}
	text := r.text()
	if len(text) > exportLimit {
		return exportText{}, module.ErrIO
	}
	return exportText{text}, nil
}

// exportToFile apunta el diálogo y sugiere un nombre. El plan se comprueba ya,
// para no abrir un diálogo sin nada que escribir, y otra vez al responder.
func (s *state) exportToFile(id uint32, revision string, target exportTarget, now time.Time) (exportFile, error) {
	if !internal(id) {
		return exportFile{}, module.ErrDenied
	}
	r, err := s.reportFor(revision, &target)
	if err != nil {
		return exportFile{}, err
	}
	if s.ticket != nil && now.Before(s.ticket.expires) {
		return exportFile{}, module.ErrBusy
	}
	var stamp *string
	if at := s.acceptedStamp(&target); at != nil {
		copied := *at
		stamp = &copied
	}
	s.ticket = &ticket{id: id, export: &target, accepted: stamp, revision: revision, expires: now.Add(pickLifetime)}
	name := suggestedName(r.race, r.strategy)
	return exportFile{Kind: "ticket", SuggestedName: &name}, nil
}

// pickedExport escribe el CSV; el ticket ya se ha comprobado que es el suyo.
func (s *state) pickedExport(selection *pickedFile, now time.Time) (exportFile, error) {
	held := s.ticket
	s.ticket = nil
	if !now.Before(held.expires) {
		return exportFile{}, errPickExpired
	}
	if selection.Path == nil {
		return exportFile{Kind: "cancelled"}, nil
	}
	if err := s.requireOpen(); err != nil {
		return exportFile{}, err
	}
	// El mismo documento y, con el aceptado, el mismo plan que se pidió.
	if held.revision != s.revision || !sameText(held.accepted, s.acceptedStamp(held.export)) {
		return exportFile{}, s.conflict()
	}
	path, err := checkedPath(*selection.Path)
	if err != nil {
		return exportFile{}, err
	}
	name := filepath.Base(path)
	if len(name) <= len(".csv") || !strings.EqualFold(filepath.Ext(name), ".csv") {
		return exportFile{}, errExportNotCsv
	}
	// Un CSV no reemplaza el documento del que sale, escrito como sea.
	if sameFile(path, s.path) || sameFile(path, s.primary()) {
		return exportFile{}, errTargetExists
	}
	r, err := s.report(held.export)
	if err != nil {
		return exportFile{}, err
	}
	data := r.csv()
	if len(data) > exportLimit {
		return exportFile{}, errFileTooLarge
	}
	if err := writeAtomic(path, data); err != nil {
		return exportFile{}, err
	}
	return exportFile{Kind: "saved", File: fileOf(path)}, nil
}
