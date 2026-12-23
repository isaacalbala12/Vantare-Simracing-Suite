package strategy

// Porta strategy_export_tests.rs.

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"golang.org/x/sys/windows"

	"vantare/core/internal/hubhost/localtime"
	"vantare/core/internal/hubhost/module"
)

func num(v float64) Number { return *numberOf(v) }

func fujiEntries() ComputeForm {
	return ComputeForm{
		Fields{Name: "Fuji 6 Horas", DurationMinutes: "360", FuelCapacityLiters: "82", PitTransitSeconds: "25",
			Track: "Fuji Speedway", Class: "Hypercar", VariantName: "Seco", VariantMode: "dry", DriverName: "Isaac",
			DriverInitials: "IS"},
		SolverFields{BasePaceSeconds: "90.472", FuelPerLapLiters: "1.83", RaceLaps: "236", VECapacityPercent: "100",
			VEPerLapPercent: "2.316", TyreLifeLaps: "43", DegradationSeconds: "0", RefuelRate: "2", VERate: "2.5",
			TyreServiceSeconds: "30", FormationSeconds: "0", FuelStep: "1", VEStep: "1", ReserveLaps: "0.8",
			ServiceMode: "parallel"},
	}
}

func fujiPit(lap uint32, fuel, energy, seconds float64) pit {
	return pit{Lap: lap, FuelLiters: num(fuel), VEPercent: num(energy), ChangeTyres: true,
		Service: serviceParallel, PitSeconds: num(seconds)}
}

// fujiResult: el plan de seis horas del diseño, 236 vueltas y cinco paradas.
func fujiResult() calculationView {
	proven, one, left := certProven, num(1), num(1.14)
	var stints []stint
	from := uint32(1)
	for _, to := range []uint32{43, 85, 127, 170, 212, 236} {
		stints = append(stints, stint{from, to})
		from = to + 1
	}
	return calculationView{
		Certificate: &proven, Steps: serviceSteps{&one, &one},
		Metrics: &metrics{num(21_664.2), 236, 5, &left, num(0.8)},
		Timeline: &timeline{Pilot: "Isaac", BasePaceSeconds: num(90.472), FuelStartLiters: num(82),
			FuelFinishLiters: num(2.1), VEStartPercent: num(100), VEFinishPercent: num(2.6), Stints: stints,
			Pits: list[pit]{fujiPit(43, 78, 99, 64.6), fujiPit(85, 77, 97, 63.8), fujiPit(127, 77, 97, 63.8),
				fujiPit(170, 78, 98, 64.2), fujiPit(212, 41, 56, 55)}},
	}
}

var zone = localtime.Of(time.FixedZone("", 3600))

func written(t testing.TB, entries ComputeForm, result calculationView, accepted *origin) (string, string) {
	t.Helper()
	r, ok := reportOf(&source{accepted, entries.Fields.Name, entries.Fields.VariantName, &entries, &result}, zone)
	if !ok {
		t.Fatal("sin informe")
	}
	return r.text(), string(r.csv())
}

// parsedCSV lee la hoja como la lee un programa: sin BOM y con comillas.
func parsedCSV(t testing.TB, data string) [][]string {
	t.Helper()
	body, ok := strings.CutPrefix(data, "\ufeff")
	if !ok || !strings.HasSuffix(body, "\r\n") {
		t.Fatalf("sin BOM o sin CRLF final: %q", data)
	}
	rows, quoted := [][]string{{""}}, false
	runes := []rune(body)
	for i := 0; i < len(runes); i++ {
		c, row := runes[i], &rows[len(rows)-1]
		next := func(want rune) bool { return i+1 < len(runes) && runes[i+1] == want }
		switch {
		case c == '"' && quoted && next('"'):
			i++
			(*row)[len(*row)-1] += `"`
		case c == '"':
			quoted = !quoted
		case c == ';' && !quoted:
			*row = append(*row, "")
		case c == '\r' && !quoted && next('\n'):
			i++
			rows = append(rows, []string{""})
		default:
			(*row)[len(*row)-1] += string(c)
		}
	}
	return rows[:len(rows)-1]
}

const fujiText = `PROPUESTA SIN ACEPTAR
Carrera: Fuji 6 Horas · Estrategia: Seco
Circuito: Fuji Speedway · Clase: Hypercar
Carrera de 360 min · 236 vueltas
Duración del plan 6:01:04 · 5 paradas · sobra 1,14 v al final (pediste 0,80 v)
Comprobado: es el plan más rápido con estos datos (de 1 L en 1 L y de 1 % en 1 %)

Salida con 82 L · 100 %
Stint 1 · vueltas 1–43 (43 vueltas) · Isaac
Parada 1 · vuelta 43 · +78 L · +99 % · ruedas nuevas · a la vez · 1:04,6 en boxes
Stint 2 · vueltas 44–85 (42 vueltas) · Isaac
Parada 2 · vuelta 85 · +77 L · +97 % · ruedas nuevas · a la vez · 1:03,8 en boxes
Stint 3 · vueltas 86–127 (42 vueltas) · Isaac
Parada 3 · vuelta 127 · +77 L · +97 % · ruedas nuevas · a la vez · 1:03,8 en boxes
Stint 4 · vueltas 128–170 (43 vueltas) · Isaac
Parada 4 · vuelta 170 · +78 L · +98 % · ruedas nuevas · a la vez · 1:04,2 en boxes
Stint 5 · vueltas 171–212 (42 vueltas) · Isaac
Parada 5 · vuelta 212 · +41 L · +56 % · ruedas nuevas · a la vez · 0:55,0 en boxes
Stint 6 · vueltas 213–236 (24 vueltas) · Isaac
Llegada con 2,1 L · 2,6 %

Datos: depósito 82 L · consumo 1,83 L/v · energía 2,316 %/v · ritmo 1:30,472 · servicio a la vez
Hecho con Vantare`

const fujiCSV = `Estado;PROPUESTA SIN ACEPTAR
Carrera;Fuji 6 Horas
Estrategia;Seco
Circuito;Fuji Speedway
Clase;Hypercar
Duración de la carrera (min);360
Garantía;Comprobado: es el plan más rápido con estos datos (de 1 L en 1 L y de 1 % en 1 %)
Duración del plan;6:01:04
Vueltas;236
Paradas;5
Sobra al final (vueltas);1,14
Reserva pedida (vueltas);0,80
Combustible de salida (L);82
Energía de salida (%);100
Combustible de llegada (L);2,1
Energía de llegada (%);2,6

Tipo;Número;Vuelta desde;Vuelta hasta;Vueltas;Piloto;Combustible (L);Energía (%);Neumáticos;Servicio;Tiempo en boxes (s);Origen
Stint;1;1;43;43;Isaac;;;;;;
Parada;1;43;43;;;78;99;Nuevos;a la vez;64,6;Automático
Stint;2;44;85;42;Isaac;;;;;;
Parada;2;85;85;;;77;97;Nuevos;a la vez;63,8;Automático
Stint;3;86;127;42;Isaac;;;;;;
Parada;3;127;127;;;77;97;Nuevos;a la vez;63,8;Automático
Stint;4;128;170;43;Isaac;;;;;;
Parada;4;170;170;;;78;98;Nuevos;a la vez;64,2;Automático
Stint;5;171;212;42;Isaac;;;;;;
Parada;5;212;212;;;41;56;Nuevos;a la vez;55;Automático
Stint;6;213;236;24;Isaac;;;;;;

Depósito (L);82
Consumo (L por vuelta);1,83
Energía (% por vuelta);2,316
Ritmo (s por vuelta);90,472
Servicio en la parada;a la vez
Hecho con Vantare
`

func TestProposalByteForByte(t *testing.T) {
	text, csv := written(t, fujiEntries(), fujiResult(), nil)
	if text != fujiText {
		t.Errorf("texto:\n%s", text)
	}
	if want := "\ufeff" + strings.ReplaceAll(fujiCSV, "\n", "\r\n"); csv != want {
		t.Errorf("csv:\n%q", csv)
	}
}

func TestAcceptedAndStaleReport(t *testing.T) {
	at := func(state string, u *unreachable) *origin { return &origin{nowText, state, u} }
	text, csv := written(t, fujiEntries(), fujiResult(), at(acceptedFresh, nil))
	if !strings.HasPrefix(text, "PLAN ACEPTADO · 19/11/2026 19:42\nCarrera: Fuji 6 Horas") ||
		strings.Contains(text, "AVISO") || parsedCSV(t, csv)[0][1] != "PLAN ACEPTADO · 19/11/2026 19:42" {
		t.Errorf("aceptado:\n%s", text)
	}
	// Una zona que cruza la medianoche mueve también el día.
	entries, result := fujiEntries(), fujiResult()
	r, _ := reportOf(&source{at(acceptedFresh, nil), "a", "b", &entries, &result}, localtime.Of(time.FixedZone("", 6*3600)))
	if r.status != "PLAN ACEPTADO · 20/11/2026 00:42" {
		t.Error(r.status)
	}
	text, csv = written(t, fujiEntries(), fujiResult(), at(acceptedStale, nil))
	if !strings.HasPrefix(text, "PLAN ACEPTADO · 19/11/2026 19:42 · DESACTUALIZADO\n"+staleNotice+
		"\nCon los datos nuevos el plan todavía llega a meta, pero puede que ya no sea el más rápido\n") {
		t.Errorf("desactualizado:\n%s", text)
	}
	lap := uint32(170)
	for _, c := range []struct {
		u        unreachable
		sentence string
	}{
		{unreachable{causeResource, &lap}, "se queda sin combustible, energía o neumáticos en la vuelta 170"},
		{unreachable{causeResource, nil}, "se queda sin combustible, energía o neumáticos antes de meta"},
		{unreachable{causeReserve, nil}, "termina sin la reserva de combustible que pediste"},
		{unreachable{causeSchedule, nil}, "el calendario ya no cubre las vueltas de la carrera"},
		{unreachable{causeOther, nil}, "no se ha podido comprobar que llegue a meta"},
	} {
		text, csv = written(t, fujiEntries(), fujiResult(), at(acceptedUnreachable, &c.u))
		if !strings.HasPrefix(text, "PLAN ACEPTADO · 19/11/2026 19:42 · DESACTUALIZADO · NO LLEGA A META\nAVISO: ") ||
			!strings.Contains(text, "Con los datos nuevos este plan NO llega a meta: "+c.sentence+"\n") ||
			!slices.ContainsFunc(parsedCSV(t, csv), func(row []string) bool {
				return row[0] == "Aviso" && strings.HasSuffix(row[1], c.sentence)
			}) {
			t.Errorf("%s:\n%s", c.u.Cause, text)
		}
	}
}

func TestReportGuaranteesAndPins(t *testing.T) {
	result := fujiResult()
	notProven, budget, fine := certNotProven, reasonBudget, reasonFineGrid
	result.Certificate, result.Reason = &notProven, &budget
	text, csv := written(t, fujiEntries(), result, nil)
	if !strings.Contains(text, "SIN GARANTÍA: plan válido, pero no se ha comprobado que sea el más rápido\nLa búsqueda se detuvo antes de poder comprobarlo\n") {
		t.Error(text)
	}
	if n := strings.Count(csv, "\r\nGarantía;"); n != 2 {
		t.Error("garantías", n)
	}
	result.Reason, result.Degraded = &fine, true
	text, _ = written(t, fujiEntries(), result, nil)
	if !strings.Contains(text, "prueba con pasos más gruesos\n") ||
		!strings.Contains(text, "El paso de carga es más grueso que el que pediste: de 1 L en 1 L y de 1 % en 1 %\n") {
		t.Error(text)
	}
	proven := certProven
	result.Certificate, result.Reason = &proven, nil
	text, _ = written(t, fujiEntries(), result, nil)
	if !strings.Contains(text, "El paso de carga es más grueso que el que pediste\n") ||
		!strings.Contains(text, "podría haber uno algo más rápido") || strings.Contains(text, "Comprobado:") {
		t.Error(text)
	}

	result = fujiResult()
	result.Timeline.Pits[1].Pinned = pinned{true, true, false}
	result.Timeline.Pits[4].Pinned.ChangeTyres = true
	result.Timeline.Pits[4].ChangeTyres = false
	text, csv = written(t, fujiEntries(), result, nil)
	for _, want := range []string{
		"Parada 2 · vuelta 85 · +77 L (fijado a mano) · +97 % (fijado a mano) · ruedas nuevas · a la vez",
		"Parada 5 · vuelta 212 · +41 L · +56 % · mismas ruedas (fijado a mano) · a la vez",
	} {
		if !strings.Contains(text, want) {
			t.Error(want)
		}
	}
	var origins []string
	for _, row := range parsedCSV(t, csv) {
		if row[0] == "Parada" {
			origins = append(origins, row[11])
		}
	}
	if !slices.Equal(origins, []string{"Automático", "Fijado a mano: combustible, energía", "Automático",
		"Automático", "Fijado a mano: neumáticos"}) || strings.Count(text, "(fijado a mano)") != 3 {
		t.Error(origins)
	}
}

func TestReportPlainAndEmpty(t *testing.T) {
	entries, result := fujiEntries(), fujiResult()
	entries.Inputs.VEPerLapPercent, entries.Fields.Track, entries.Fields.Class = "0", "", ""
	result.Metrics.PitCount, result.Metrics.FuelReserveRealLaps = 0, nil
	result.Timeline.Pits, result.Timeline.Stints = nil, list[stint]{{1, 1}}
	result.Timeline.VEStartPercent, result.Timeline.VEFinishPercent = num(0), num(0)
	text, csv := written(t, entries, result, nil)
	for _, want := range []string{"Duración del plan 6:01:04 · sin paradas · reserva pedida 0,80 v\n",
		"Stint 1 · vueltas 1–1 (1 vuelta) · Isaac\n", "Salida con 82 L\n", "Llegada con 2,1 L\n"} {
		if !strings.Contains(text, want) {
			t.Error(want, text)
		}
	}
	if strings.Contains(text, "Circuito") || strings.Contains(text, "Clase") || strings.Contains(text, "energía 0") ||
		strings.Contains(csv, "\r\nParada;") {
		t.Error(text)
	}
	noSolution := certNoSolution
	for name, edit := range map[string]func(*calculationView){
		"sin calendario": func(r *calculationView) { r.Timeline = nil },
		"sin cifras":     func(r *calculationView) { r.Metrics = nil },
		"sin solución":   func(r *calculationView) { r.Certificate = &noSolution },
		"sin certificado": func(r *calculationView) {
			r.Certificate = nil
		},
	} {
		result := fujiResult()
		edit(&result)
		if _, ok := reportOf(&source{entries: &entries, result: &result}, zone); ok {
			t.Error(name)
		}
	}
}

func TestSpreadsheetNeverRunsAText(t *testing.T) {
	for _, start := range []string{"=", "+", "-", "@", "\t", "\r", " =", "\u00a0@", "\n="} {
		hostile := start + "SUM(1+1)"
		entries, result := fujiEntries(), fujiResult()
		entries.Fields.Name, entries.Fields.VariantName, entries.Fields.Track, entries.Fields.Class = hostile, hostile, hostile, hostile
		result.Timeline.Pilot = hostile
		text, csv := written(t, entries, result, nil)
		texts := 0
		for _, row := range parsedCSV(t, csv) {
			for _, cell := range row {
				first := strings.TrimLeft(cell, " \u00a0")
				if first != "" && strings.ContainsRune("=+-@\t\r\n", rune(first[0])) ||
					cell != "" && strings.ContainsRune("=+-@\t\r\n", rune(cell[0])) {
					t.Errorf("%q: %q", start, cell)
				}
				if strings.Contains(cell, "SUM(1+1)") {
					texts++
					if !strings.HasPrefix(cell, "'") || strings.ReplaceAll(cell, "'", "") != hostile {
						t.Errorf("%q: %q", start, cell)
					}
				}
			}
		}
		if texts != 10 {
			t.Errorf("%q: %d textos", start, texts)
		}
		for _, line := range strings.Split(text, "\n") {
			if line != "" && strings.ContainsRune("=+-@\t\r", rune(line[0])) {
				t.Errorf("%q: %q", start, line)
			}
			if strings.Contains(line, "SUM") && !strings.HasPrefix(line, "Carrera: ") &&
				!strings.HasPrefix(line, "Circuito: ") && !strings.HasPrefix(line, "Stint ") {
				t.Errorf("%q: %q", start, line)
			}
		}
	}
	// Un separador de otra región no abre una fórmula, y un número no se toca.
	for text, want := range map[string]string{
		"a,=1": "a,'=1", "a; +1": "a;' +1", "a\t@x": "a\t'@x", "a\r\n-1": "a\r\n'-1", "-1": "'-1", "a-1": "a-1",
	} {
		if got := neutralized(text); got != want {
			t.Errorf("neutralized(%q) = %q, quiero %q", text, got, want)
		}
	}
	if got := csvLine(numberCell(-1.5), textCell("-1,5"), cell{}); got != `-1,5;"'-1,5";` {
		t.Error(got)
	}
}

func TestCSVEscapingAndUTF8(t *testing.T) {
	entries := fujiEntries()
	entries.Fields.Name = `Fuji; "6" Horas`
	entries.Fields.VariantName = "línea\r\nnueva;\"x\""
	entries.Fields.Track = "Montmeló · España"
	entries.Fields.Class = "a\u202eb\u2028c"
	text, csv := written(t, entries, fujiResult(), nil)
	for _, want := range []string{"Carrera;\"Fuji; \"\"6\"\" Horas\"\r\n", "Estrategia;\"línea\r\nnueva;\"\"x\"\"\"\r\n",
		"Circuito;Montmeló · España\r\n", "Clase;a b c\r\n"} {
		if !strings.Contains(csv, want) {
			t.Errorf("falta %q", want)
		}
	}
	for _, row := range parsedCSV(t, csv) {
		if n := len(row); n != 1 && n != 2 && n != 12 {
			t.Error(row)
		}
	}
	// Lo que corta o reordena una línea es un espacio también en el texto.
	if !strings.Contains(text, "Clase: a b c\n") || !strings.Contains(text, "Estrategia: línea  nueva;\"x\"\n") {
		t.Error(text)
	}
}

func TestBiggestPlanFits(t *testing.T) {
	big := strings.Repeat(`"`, textLimit)
	entries, result := fujiEntries(), fujiResult()
	entries.Fields.Name, entries.Fields.VariantName, entries.Fields.Track, entries.Fields.Class = big, big, big, big
	result.Timeline.Pilot, result.Timeline.Stints, result.Timeline.Pits = big, nil, nil
	for i := range uint32(pitLimit + 1) {
		result.Timeline.Stints = append(result.Timeline.Stints, stint{i*10 + 1, i*10 + 10})
		if i < pitLimit {
			p := fujiPit(i*10+10, 999.999, 100, 3599.9)
			p.Pinned = pinned{true, true, true}
			result.Timeline.Pits = append(result.Timeline.Pits, p)
		}
	}
	text, csv := written(t, entries, result, nil)
	if len(text) >= exportLimit || len(csv) >= exportLimit {
		t.Fatal(len(text), len(csv))
	}
	frame, err := marshal(textReply{exportText{text}})
	if err != nil || len(frame) >= (1<<20)/8 {
		t.Fatal(len(frame), err)
	}
}

func TestSuggestedName(t *testing.T) {
	for _, c := range [][3]string{
		{"Fuji 6 Horas", "Seco", "Fuji 6 Horas - Seco.csv"}, {"Fuji 6 Horas", "", "Fuji 6 Horas.csv"},
		{"", "", fallbackName}, {"  ", "\t", fallbackName}, {`a/b\c:d*e?f"g<h>i|j`, "k", "a b c d e f g h i j - k.csv"},
		{"...", "...", fallbackName}, {".env", "", "env.csv"}, {"CON", "", "Plan CON.csv"}, {"nul", "", "Plan nul.csv"},
		{"COM1", "", "Plan COM1.csv"}, {"con.txt", "", "Plan con.txt.csv"}, {"fin.", "", "fin.csv"},
		{"a\u202eb\u200fc\ad\x00e", "", "a b c d e.csv"},
		{"Gran Premio de España", "Ñandú", "Gran Premio de España - Ñandú.csv"},
	} {
		if got := suggestedName(c[0], c[1]); got != c[2] {
			t.Errorf("%q %q: %q", c[0], c[1], got)
		}
	}
	for _, c := range [][2]string{{"../../Windows/system32", "x"}, {"LPT\u00b2", ""}, {"=cmd|' /C calc'!A0", ""},
		{`\\servidor\recurso`, `C:\x`}, {"aux", "prn"}, {"NUL.txt", ""}, {".env.local", ""}, {"~$plan", `..\..`},
		{strings.Repeat("ñ", 300), strings.Repeat("é", 300)}} {
		name := suggestedName(c[0], c[1])
		if fileOf(name) == nil || !strings.HasSuffix(name, ".csv") || strings.HasPrefix(name, ".") ||
			len(name) > stemLimit+9 || !utf8.ValidString(name) {
			t.Errorf("%q: %q", c, name)
		}
	}
	if got := suggestedName(strings.Repeat("a", 512), ""); len(got) != stemLimit+4 {
		t.Error(len(got))
	}
}

func TestAtomicCSV(t *testing.T) {
	r := newRoot(t)
	path := r.file("plan.csv")
	write := func(data string) {
		t.Helper()
		if err := writeAtomic(path, []byte(data)); err != nil {
			t.Fatal(err)
		}
		if got := r.listing(); len(got) != 1 || got["plan.csv"] != data {
			t.Fatalf("%v", got)
		}
	}
	write("\ufeffuno\r\n")
	write(strings.Repeat("x", 5000))
	write("nuevo")

	// Abierto como lo abre una hoja de cálculo: comparte leer, nunca borrar.
	name, _ := windows.UTF16PtrFromString(path)
	for _, access := range []uint32{windows.GENERIC_READ, windows.GENERIC_READ | windows.GENERIC_WRITE} {
		held, err := windows.CreateFile(name, access, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil,
			windows.OPEN_EXISTING, 0, 0)
		if err != nil {
			t.Fatal(err)
		}
		wantError(t, writeAtomic(path, []byte("otro")), errFileInUse)
		_ = windows.CloseHandle(held)
		if got := r.listing(); len(got) != 1 || got["plan.csv"] != "nuevo" {
			t.Fatalf("%v", got)
		}
	}
	// De solo lectura no se reemplaza.
	if err := os.Chmod(path, 0o444); err != nil {
		t.Fatal(err)
	}
	wantError(t, writeAtomic(path, []byte("otro")), errFileUnavailable)
	if err := os.Chmod(path, 0o666); err != nil || string(r.read("plan.csv")) != "nuevo" {
		t.Fatal(err)
	}
	// Una carpeta en medio o que no existe.
	if err := os.Mkdir(r.file("carpeta.csv"), 0o777); err != nil {
		t.Fatal(err)
	}
	r.write("carpeta.csv/dentro.txt", []byte("a"))
	for _, target := range []string{r.file("carpeta.csv"), r.file(`no-existe\plan.csv`)} {
		wantError(t, writeAtomic(target, []byte("x")), errFileUnavailable)
	}
	if len(r.listing()) != 2 || string(r.read("carpeta.csv/dentro.txt")) != "a" {
		t.Fatal(r.listing())
	}
}

// Ningún temporal sobrevive, falle el paso que falle, tampoco con un pánico ni
// con un nombre del tamaño máximo.
func TestNoTemporaryFileSurvives(t *testing.T) {
	r := newRoot(t)
	r.write("plan.csv", []byte("viejo"))
	broken := errors.New("disco")
	ok := func(*os.File, []byte) error { return nil }
	for name, c := range map[string]struct {
		put     func(*os.File, []byte) error
		publish func(string, string) error
	}{
		"escritura":   {func(f *os.File, _ []byte) error { _, _ = f.WriteString("medio"); return broken }, os.Rename},
		"publicación": {ok, func(string, string) error { return broken }},
	} {
		wantError(t, writeThrough(r.file("plan.csv"), []byte("x"), c.put, c.publish), errFileUnavailable)
		if got := r.listing(); len(got) != 1 || got["plan.csv"] != "viejo" {
			t.Fatal(name, got)
		}
	}
	func() {
		defer func() { _ = recover() }()
		_ = writeThrough(r.file("plan.csv"), nil, func(*os.File, []byte) error { panic("a medias") }, os.Rename)
	}()
	if got := r.listing(); len(got) != 1 {
		t.Fatal(got)
	}
	long := strings.Repeat("n", nameLimit-5) + ".csv"
	if err := writeAtomic(r.file(long), []byte("x")); err != nil && len(r.dir)+len(long) < 250 {
		t.Fatal(err)
	}
}

func TestExportTargetAndReplies(t *testing.T) {
	for text, ok := range map[string]bool{
		`{"kind":"proposal","computeId":7}`: true, `{"kind":"accepted"}`: true, `{"kind":"proposal"}`: false,
		`{"kind":"proposal","computeId":-1}`: false, `{"kind":"proposal","computeId":7,"path":"C:/x.csv"}`: false,
		`{"kind":"accepted","computeId":7}`: false, `{"kind":"file"}`: false, `{"computeId":7}`: false, `"accepted"`: false,
	} {
		var target exportTarget
		if err := json.Unmarshal([]byte(text), &target); (err == nil) != ok {
			t.Error(text, err)
		}
	}
	name := "a.csv"
	for want, value := range map[string]exportFile{
		`{"kind":"ticket","suggestedName":"a.csv"}`: {Kind: "ticket", SuggestedName: &name},
		`{"kind":"saved","file":{"name":"a.csv"}}`:  {Kind: "saved", File: &fileName{name}},
		`{"kind":"cancelled"}`:                      {Kind: "cancelled"},
	} {
		got, err := marshal(value)
		if err != nil || string(got) != want {
			t.Error(string(got), err)
		}
	}
}

// --- La sesión y los tickets ---

func ask(s *state, target exportTarget, at time.Time) (exportFile, error) {
	return s.exportToFile(pickID, s.view().Revision, target, at)
}

func answerExport(s *state, path *string, at time.Time) (exportFile, error) {
	return s.pickedExport(&pickedFile{pickID, path}, at)
}

func choose(s *state, target exportTarget, path string) (exportFile, error) {
	if _, err := ask(s, target, now); err != nil {
		return exportFile{}, err
	}
	return answerExport(s, &path, now)
}

func proposalOf(v view) exportTarget { return exportTarget{"proposal", v.Plan.ComputeID} }

var acceptedTarget = exportTarget{Kind: "accepted"}

func exported(s *state, target exportTarget) (string, error) {
	out, err := s.exportAsText(s.view().Revision, &target)
	return out.Text, err
}

func TestExportFromTheSession(t *testing.T) {
	r := newRoot(t)
	s, proposal := planned(t, r)
	text := must[string](t)(exported(s, proposalOf(proposal)))
	if !strings.HasPrefix(text, "PROPUESTA SIN ACEPTAR\nCarrera: Fuji · Estrategia: Base\n") ||
		!strings.Contains(text, "Parada 1 · vuelta ") || !strings.HasSuffix(text, footer) {
		t.Fatal(text)
	}
	_, err := exported(s, acceptedTarget)
	wantError(t, err, errNothingToExport)
	accept(t, s)
	text = must[string](t)(exported(s, acceptedTarget))
	first, _, _ := strings.Cut(text, "\n")
	if _, err := time.Parse("02/01/2006 15:04", strings.TrimPrefix(first, "PLAN ACEPTADO · ")); err != nil {
		t.Fatal(first)
	}
	// Con otros datos sigue ahí, desactualizado.
	inputs := eventInputs()
	inputs.FuelPerLapLiters = "1.95"
	confirmInputsOf(t, s, eventFields(), &inputs)
	if text = must[string](t)(exported(s, acceptedTarget)); !strings.Contains(text, "DESACTUALIZADO") {
		t.Fatal(text)
	}
}

func TestExportOnlyACalculatedUneditedPlan(t *testing.T) {
	r := newRoot(t)
	s := r.state()
	_, err := s.exportAsText("0", &acceptedTarget)
	wantError(t, err, module.ErrDenied)
	empty := must[view](t)(s.open())
	_, err = s.exportAsText("x", &acceptedTarget)
	wantError(t, err, module.ErrRejected)
	_, err = s.exportAsText(strings.Repeat("0", 64), &acceptedTarget)
	wantError(t, err, &module.Error{Kind: "strategyConflict"})
	_, err = s.exportAsText(empty.Revision, &acceptedTarget)
	wantError(t, err, errNothingToExport)

	s, v := planned(t, newRoot(t))
	wrong := *v.Plan.ComputeID + 1
	_, err = exported(s, exportTarget{"proposal", &wrong})
	wantError(t, err, &module.Error{Kind: "strategyConflict"})
	must[view](t)(s.edit(v.Revision, *v.Plan.ComputeID, func(e *editing) error { return moveAnyStop(e) }))
	_, err = exported(s, proposalOf(v))
	wantError(t, err, errEditPending)
	recalculating := must[view](t)(s.recalculate(v.Revision, *v.Plan.ComputeID))
	_, err = exported(s, proposalOf(recalculating))
	wantError(t, err, module.ErrBusy)
	join(s)
}

// moveAnyStop mueve la primera parada que se deje.
func moveAnyStop(e *editing) error {
	for i := range e.edited.PitStopLaps {
		for _, delta := range []int8{1, -1} {
			if e.moveStop(uint32(i), delta) == nil {
				return nil
			}
		}
	}
	return module.ErrRejected
}

func TestExportTicket(t *testing.T) {
	r := newRoot(t)
	s, v := planned(t, r)
	target := proposalOf(v)
	_, err := s.exportToFile(7, v.Revision, target, now)
	wantError(t, err, module.ErrDenied)

	got := must[exportFile](t)(ask(s, target, now))
	if got.Kind != "ticket" || *got.SuggestedName != "Fuji - Base.csv" {
		t.Fatal(got)
	}
	_, err = ask(s, target, now.Add(pickLifetime-time.Millisecond))
	wantError(t, err, module.ErrBusy)
	_, err = s.pickFile(pickID+1, modeOpen, v.Revision, now)
	wantError(t, err, module.ErrBusy)
	// Ni como diálogo de archivo ni con otro id.
	_, err = s.pickedFile(&pickedFile{ID: pickID}, now)
	wantError(t, err, module.ErrDenied)

	path := r.file("Fuji.CSV")
	saved := must[exportFile](t)(answerExport(s, &path, now))
	if saved.Kind != "saved" || saved.File.Name != "Fuji.CSV" || !strings.HasPrefix(string(r.read("Fuji.CSV")), "\ufeffEstado;PROPUESTA") {
		t.Fatal(saved)
	}
	if s.ticket != nil {
		t.Fatal("el ticket es de un solo uso")
	}
	before := r.listing()
	must[exportFile](t)(ask(s, target, now))
	if got := must[exportFile](t)(answerExport(s, nil, now)); got.Kind != "cancelled" || s.ticket != nil {
		t.Fatal(got)
	}
	must[exportFile](t)(ask(s, target, now))
	_, err = answerExport(s, &path, now.Add(pickLifetime))
	wantError(t, err, errPickExpired)
	// Un ticket de archivo no escribe un CSV.
	must[view](t)(s.pickFile(pickID, modeSaveAs, v.Revision, now))
	if s.ticket.export != nil {
		t.Fatal("ticket de archivo")
	}
	must[view](t)(s.pickedFile(&pickedFile{ID: pickID}, now))
	if !slices.Equal(keys(before), keys(r.listing())) {
		t.Fatal(r.listing())
	}
}

func keys(m map[string]string) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func TestExportRefusesWhatChangedAndWhatIsNotACSV(t *testing.T) {
	r := newRoot(t)
	s, v := planned(t, r)
	path := r.file("plan.csv")
	// Cambia el documento entre el ticket y la respuesta.
	must[exportFile](t)(ask(s, proposalOf(v), now))
	accept(t, s)
	_, err := answerExport(s, &path, now)
	wantError(t, err, &module.Error{Kind: "strategyConflict"})
	// Se acepta otro plan durante el diálogo: es otro plan.
	must[exportFile](t)(ask(s, acceptedTarget, now))
	s.accepted.active.plan.AcceptedAt = "2027-01-01T00:00:00Z"
	_, err = answerExport(s, &path, now)
	wantError(t, err, &module.Error{Kind: "strategyConflict"})
	accept(t, s)
	must[view](t)(s.save(s.revision))
	before := r.listing()
	for _, c := range []struct {
		path string
		want *module.Error
	}{
		{r.file("plan.txt"), errExportNotCsv}, {r.file("plan"), errExportNotCsv}, {r.file(".csv"), errExportNotCsv},
		{r.file("plan.csv.exe"), errExportNotCsv}, {`plan.csv`, errFileUnavailable},
		{r.file(`CON.csv`), errFileUnavailable}, {`\\servidor\x\plan.csv`, errFileUnavailable},
		{`\\?\` + path, errFileUnavailable}, {r.file("plan.csv") + " ", errFileUnavailable},
		{r.primary() + ":flujo.csv", errFileUnavailable}, {r.file(`no-existe\plan.csv`), errFileUnavailable},
		{r.primary(), errExportNotCsv},
	} {
		_, err := choose(s, acceptedTarget, c.path)
		var got *module.Error
		if !errors.As(err, &got) || got.Kind != c.want.Kind {
			t.Errorf("%s: %v", c.path, err)
		}
	}
	if got := r.listing(); !slices.Equal(keys(before), keys(got)) || got[primaryName] != before[primaryName] {
		t.Fatal(keys(got))
	}
}

func TestExportNeverReplacesTheDocument(t *testing.T) {
	r := newRoot(t)
	s, _ := planned(t, r)
	accept(t, s)
	must[view](t)(s.save(s.revision))
	// Un documento que vive en un .csv elegido por la persona.
	must[view](t)(s.pickFile(pickID, modeSaveAs, s.revision, now))
	document := r.file("documento.csv")
	must[view](t)(s.pickedFile(&pickedFile{pickID, &document}, now))
	before := r.read("documento.csv")
	for _, path := range []string{document, r.file("DOCUMENTO.CSV"), strings.ReplaceAll(document, `\`, "/")} {
		_, err := choose(s, acceptedTarget, path)
		wantError(t, err, errTargetExists)
	}
	if string(r.read("documento.csv")) != string(before) {
		t.Fatal("documento cambiado")
	}
	// Un atajo .csv al primario es el primario.
	if err := os.Symlink(r.primary(), r.file("atajo.csv")); err == nil {
		_, err = choose(s, acceptedTarget, r.file("atajo.csv"))
		wantError(t, err, errTargetExists)
	} else {
		t.Log("sin enlaces simbólicos:", err)
	}
	// Un enlace duro se reemplaza como nombre; el documento queda entero.
	link := r.file("enlace.csv")
	if err := os.Link(document, link); err != nil {
		t.Skip("sin enlaces duros:", strconv.Quote(err.Error()))
	}
	must[exportFile](t)(choose(s, acceptedTarget, link))
	if string(r.read("documento.csv")) != string(before) || string(r.read("enlace.csv")) == string(before) {
		t.Fatal("el enlace duro tocó el documento")
	}
}

// La carpeta elegida se vuelve una unión mientras se escribe: no se renombra a
// través de ella.
func TestTheTargetIsCheckedAgainBeforeRenaming(t *testing.T) {
	r := newRoot(t)
	real, link := r.file("real"), r.file("union")
	if err := os.Mkdir(real, 0o700); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", filepath.FromSlash(link), filepath.FromSlash(real)).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	r.write("plan.tmp", []byte("x"))
	if err := publishFile(r.file("plan.tmp"), filepath.Join(link, "plan.csv")); err != errNotPlainFile {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(real, "plan.csv")); err == nil {
		t.Fatal("escrito a través de la unión")
	}
}
