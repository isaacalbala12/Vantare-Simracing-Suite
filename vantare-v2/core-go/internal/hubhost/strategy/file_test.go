package strategy

// Porta strategy_file_tests.rs.

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"vantare/core/internal/hubhost/module"
	core "vantare/core/internal/strategy"
)

var conflictError = &module.Error{Kind: "strategyConflict"}

// opened es el primario abierto y limpio.
func opened(t testing.TB, r root) (*state, view) {
	t.Helper()
	r.write(primaryName, document(t, "2.1.0", "event-1"))
	s := r.state()
	return s, must[view](t)(s.open())
}

// makeDirty crea un evento encima de lo abierto.
func makeDirty(t testing.TB, s *state) view {
	t.Helper()
	fields := eventFields()
	fields.Name, fields.FuelCapacityLiters = "Unsaved", "82"
	return must[view](t)(s.create(&createParams{Revision: s.view().Revision, Fields: fields}, now))
}

func pick(s *state, mode fileMode, at time.Time) (view, error) {
	return s.pickFile(pickID, mode, s.view().Revision, at)
}

func answerFile(s *state, path *string, at time.Time) (view, error) {
	return s.pickedFile(&pickedFile{pickID, path}, at)
}

func chooseFile(s *state, mode fileMode, path string) (view, error) {
	if _, err := pick(s, mode, now); err != nil {
		return view{}, err
	}
	return answerFile(s, &path, now)
}

func activeEvent(v view) string {
	if v.ActiveEventID == nil {
		return ""
	}
	return *v.ActiveEventID
}

func sameJSON(t testing.TB, a, b any) bool {
	t.Helper()
	x, errX := marshal(a)
	y, errY := marshal(b)
	if errX != nil || errY != nil {
		t.Fatal(errX, errY)
	}
	return bytes.Equal(x, y)
}

func copies(r root) []string {
	return slices.DeleteFunc(keys(r.listing()), func(n string) bool { return !strings.HasSuffix(n, ".invalid") })
}

func TestTicketRules(t *testing.T) {
	r := newRoot(t)
	s, v := opened(t, r)
	_, err := s.pickFile(7, modeOpen, v.Revision, now)
	wantError(t, err, module.ErrDenied)
	_, err = s.pickFile(0xffff_ffff, modeOpen, v.Revision, now)
	wantError(t, err, module.ErrDenied)
	_, err = s.pickFile(pickID, modeOpen, strings.Repeat("0", 64), now)
	wantError(t, err, conflictError)
	_, err = s.pickFile(pickID, modeOpen, "not a revision", now)
	wantError(t, err, module.ErrRejected)

	if got := must[view](t)(pick(s, modeOpen, now)); !sameJSON(t, got, v) {
		t.Fatal("la petición cambió la vista")
	}
	for _, mode := range []fileMode{modeOpen, modeSaveAs} {
		_, err = s.pickFile(pickID+1, mode, v.Revision, now.Add(pickLifetime-time.Millisecond))
		wantError(t, err, module.ErrBusy)
	}
	// Un ticket muerto no impide el siguiente.
	must[view](t)(s.pickFile(pickID+1, modeOpen, v.Revision, now.Add(pickLifetime)))

	// Solo su id, y una vez.
	r.write("other.json", document(t, "2.1.0", "event-9"))
	other := r.file("other.json")
	_, err = answerFile(s, &other, now.Add(pickLifetime))
	wantError(t, err, module.ErrDenied)
	s.ticket = nil
	must[view](t)(pick(s, modeOpen, now))
	_, err = s.pickedFile(&pickedFile{pickID + 1, &other}, now)
	wantError(t, err, module.ErrDenied)
	if got := must[view](t)(answerFile(s, &other, now)); activeEvent(got) != "event-9" {
		t.Fatal(activeEvent(got))
	}
	_, err = answerFile(s, &other, now)
	wantError(t, err, module.ErrDenied)

	// Caduca a los 120 s; un segundo antes todavía vale.
	if pickLifetime != 120*time.Second {
		t.Fatal(pickLifetime)
	}
	must[view](t)(pick(s, modeOpen, now))
	_, err = answerFile(s, &other, now.Add(pickLifetime))
	wantError(t, err, errPickExpired)
	_, err = answerFile(s, &other, now)
	wantError(t, err, module.ErrDenied)
	must[view](t)(pick(s, modeSaveAs, now))
	_, err = answerFile(s, nil, now.Add(pickLifetime))
	wantError(t, err, errPickExpired)
	must[view](t)(pick(s, modeOpen, now))
	must[view](t)(answerFile(s, &other, now.Add(pickLifetime-time.Second)))

	// Cancelar consume el ticket y no cambia nada.
	before := s.view()
	must[view](t)(pick(s, modeOpen, now))
	if got := must[view](t)(answerFile(s, nil, now)); !sameJSON(t, got, before) {
		t.Fatal("cancelar cambió algo")
	}
	_, err = answerFile(s, nil, now)
	wantError(t, err, module.ErrDenied)
}

func TestTicketDiesWithAccessOrAccount(t *testing.T) {
	r := newRoot(t)
	s := r.state()
	_, err := s.pickFile(pickID, modeOpen, strings.Repeat("0", 64), now)
	wantError(t, err, module.ErrDenied)

	s, _ = opened(t, r)
	target := r.file("never.json")
	a, b := "account-a", "account-b"
	must[view](t)(pick(s, modeSaveAs, now))
	if !s.observe(&a, "", true) || !s.observe(&b, "", true) {
		t.Fatal("sin acceso")
	}
	_, err = answerFile(s, &target, now)
	wantError(t, err, module.ErrDenied)
	must[view](t)(s.open())
	must[view](t)(pick(s, modeSaveAs, now))
	s.observe(&b, "", false)
	_, err = answerFile(s, &target, now)
	wantError(t, err, module.ErrDenied)
	if _, err := os.Stat(target); err == nil {
		t.Fatal("se creó el archivo")
	}
}

func TestAnswerRechecksTheRequest(t *testing.T) {
	r := newRoot(t)
	s, v := opened(t, r)
	r.write("other.json", document(t, "2.1.0", "event-9"))
	other := r.file("other.json")
	// Cambia el documento entre la petición y la respuesta.
	must[view](t)(pick(s, modeOpen, now))
	r.write(primaryName, document(t, "2.1.0", "event-5"))
	changed := must[view](t)(s.discard(v.Revision))
	_, err := answerFile(s, &other, now)
	wantError(t, err, conflictError)
	// Un borrador sin guardar aparece entre medias.
	for _, mode := range []fileMode{modeOpen, modeSaveAs} {
		must[view](t)(pick(s, mode, now))
		draft := makeDirty(t, s)
		_, err = answerFile(s, &other, now)
		wantError(t, err, conflictError)
		if s.view().Revision != draft.Revision || !s.view().Dirty {
			t.Fatal("se abrió o guardó")
		}
		must[view](t)(s.discard(draft.Revision))
	}
	if s.view().Revision != changed.Revision {
		t.Fatal(s.view().Revision)
	}
}

func TestOpenRefusesUnfinishedWork(t *testing.T) {
	r := newRoot(t)
	s, v := planned(t, r)
	// Un cálculo en marcha.
	release := make(chan struct{})
	if err := s.calc.start(func(context.Context) outcome { <-release; return outcome{fail: errCalculation} }); err != nil {
		t.Fatal(err)
	}
	_, err := pick(s, modeOpen, now)
	wantError(t, err, module.ErrBusy)
	// y uno que arranca después del ticket hace busy la respuesta.
	close(release)
	join(s)
	v = computeForm(t, s, eventForm())
	must[view](t)(pick(s, modeOpen, now))
	release = make(chan struct{})
	if err := s.calc.start(func(context.Context) outcome { <-release; return outcome{fail: errCalculation} }); err != nil {
		t.Fatal(err)
	}
	other := r.file("other.json")
	r.write("other.json", document(t, "2.1.0", "event-9"))
	_, err = answerFile(s, &other, now)
	wantError(t, err, module.ErrBusy)
	close(release)
	join(s)

	// Una edición pendiente, antes y después del ticket.
	v = computeForm(t, s, eventForm())
	must[view](t)(pick(s, modeOpen, now))
	must[view](t)(s.edit(v.Revision, *v.Plan.ComputeID, moveAnyStop))
	_, err = answerFile(s, &other, now)
	wantError(t, err, errEditPending)
	_, err = pick(s, modeOpen, now)
	wantError(t, err, errEditPending)
	must[view](t)(s.resetEdit(v.Revision, *v.Plan.ComputeID))
	must[view](t)(pick(s, modeOpen, now))
	s.ticket = nil

	makeDirty(t, s)
	_, err = pick(s, modeOpen, now)
	wantError(t, err, errDirty)
}

func TestOpenedFileIsWhereTheDocumentLives(t *testing.T) {
	r := newRoot(t)
	s, first := opened(t, r)
	primary := r.read(primaryName)
	other := document(t, "2.1.0", "event-9")
	r.write("a.json", other)
	if first.File.Name != primaryName {
		t.Fatal(first.File)
	}
	v := must[view](t)(chooseFile(s, modeOpen, r.file("a.json")))
	if v.File.Name != "a.json" || activeEvent(v) != "event-9" || v.State != stateReady || v.Dirty ||
		v.Plan.State != planUncalculated || v.Revision != hash(other) || !bytes.Equal(r.read("a.json"), other) {
		t.Fatalf("%+v", v)
	}
	v = must[view](t)(s.selectStrategy("event-9", "variant-2", v.Revision))
	if *v.ActiveStrategyID != "variant-2" || !bytes.Contains(r.read("a.json"), []byte(`"activeStrategyId":"variant-2"`)) {
		t.Fatal("select no escribió el archivo abierto")
	}
	must[view](t)(s.save(makeDirty(t, s).Revision))
	if !bytes.Contains(r.read("a.json"), []byte("Unsaved")) || !bytes.Equal(r.read(primaryName), primary) {
		t.Fatal("se guardó en otro sitio")
	}
	// discard relee ese archivo, y volver a abrir la pantalla lo conserva.
	r.write("a.json", document(t, "2.1.0", "event-8"))
	v = must[view](t)(s.discard(s.view().Revision))
	if activeEvent(v) != "event-8" || v.File.Name != "a.json" {
		t.Fatal(activeEvent(v))
	}
	if v = must[view](t)(s.open()); v.File.Name != "a.json" || activeEvent(v) != "event-8" {
		t.Fatal(v.File)
	}
	// Un conflicto en ese archivo responde con su vista.
	r.write("a.json", document(t, "2.1.0", "event-7"))
	_, err := s.save(makeDirty(t, s).Revision)
	wantError(t, err, conflictError)
	current := err.(*module.Error).Data.(conflictData).Current
	if current.File.Name != "a.json" || activeEvent(current) != "event-7" {
		t.Fatalf("%+v", current)
	}
	// Otra cuenta vuelve al primario.
	account := "account-b"
	s.observe(&account, "", true)
	_, err = s.viewOpened()
	wantError(t, err, module.ErrDenied)
	if v = must[view](t)(s.open()); v.File.Name != primaryName {
		t.Fatal(v.File)
	}
}

func TestDamagedFutureAndHugeFiles(t *testing.T) {
	r, elsewhere := newRoot(t), newRoot(t) // elsewhere: el escritorio de la persona
	s, _ := opened(t, r)
	damaged := []byte("{ damaged")
	elsewhere.write("broken.json", damaged)
	before := elsewhere.listing()
	for range 2 { // la segunda vez encuentra su copia
		v := must[view](t)(chooseFile(s, modeOpen, elsewhere.file("broken.json")))
		if v.State != stateRecovered || v.File.Name != "broken.json" || v.Revision != hash(damaged) {
			t.Fatalf("%+v", v)
		}
		names := copies(r)
		if len(names) != 1 || names[0] != "strategy-invalid-"+hash(damaged)[:16]+".json.invalid" ||
			!bytes.Equal(r.read(names[0]), damaged) {
			t.Fatal(names)
		}
		if got := elsewhere.listing(); len(got) != len(before) || got["broken.json"] != string(damaged) {
			t.Fatal(got)
		}
	}
	// discard de uno que se rompió después.
	elsewhere.write("a.json", document(t, "2.1.0", "event-9"))
	v := must[view](t)(chooseFile(s, modeOpen, elsewhere.file("a.json")))
	elsewhere.write("a.json", []byte("{ broke later"))
	before = elsewhere.listing()
	if v = must[view](t)(s.discard(v.Revision)); v.State != stateRecovered || len(copies(r)) != 2 ||
		len(elsewhere.listing()) != len(before) {
		t.Fatalf("%+v", v)
	}

	// Una versión futura no se puede pisar.
	future := document(t, "9.0.0", "event-9")
	r.write("future.json", future)
	v = must[view](t)(chooseFile(s, modeOpen, r.file("future.json")))
	if v.State != stateProtected || v.File.Name != "future.json" || v.Revision != hash(future) {
		t.Fatalf("%+v", v)
	}
	_, err := s.save(v.Revision)
	wantError(t, err, module.ErrProtected)
	_, err = pick(s, modeSaveAs, now)
	wantError(t, err, module.ErrProtected)
	if !bytes.Equal(r.read("future.json"), future) || len(copies(r)) != 2 {
		t.Fatal("se tocó el futuro")
	}

	// Más de 12 MiB: el documento se queda; justo en el límite se lee.
	before = r.listing()
	r.write("big.json", make([]byte, core.MaxBytes+1))
	_, err = chooseFile(s, modeOpen, r.file("big.json"))
	wantError(t, err, errFileTooLarge)
	if s.view().File.Name != "future.json" || len(copies(r)) != 2 {
		t.Fatal(s.view().File)
	}
	r.write("limit.json", make([]byte, core.MaxBytes))
	if v = must[view](t)(chooseFile(s, modeOpen, r.file("limit.json"))); v.State != stateRecovered {
		t.Fatal(v.State)
	}
}

func TestUnreadableAndImpossiblePaths(t *testing.T) {
	r := newRoot(t)
	s, v := opened(t, r)
	if err := os.Mkdir(r.file("folder.json"), 0o777); err != nil {
		t.Fatal(err)
	}
	r.write(".env.json", document(t, "2.1.0", "event-9"))
	for _, name := range []string{"missing.json", "folder.json", ".env.json"} {
		_, err := chooseFile(s, modeOpen, r.file(name))
		wantError(t, err, errFileUnavailable)
		if !sameJSON(t, s.view(), v) {
			t.Fatal(name)
		}
	}
	before := keys(r.listing())
	paths := []string{
		"", "x.json", "relative/x.json", "sub/x.json", r.dir + `\..\x.json`, r.dir + `\sub\..\x.json`, r.dir + `\.\x.json`,
		r.file("a.json."), r.file("a.json "), r.file("a.json:stream"), r.file("a.json::$DATA"), r.file(primaryName + ":x"),
		r.file(".env"), r.file(".ENV.local"), r.file("x.invalid"), r.file("x.INVALID"), r.dir + `\.env\x.json`,
		r.file("x") + "\x00.json", `\\server\share\a.json`, `\\?\` + r.file("a.json"), `\\.\pipe\vantare`,
		`\\.\C:\x.json`, "C:drive-relative.json", `\rooted.json`, r.file(strings.Repeat("n", 300) + ".json"),
		r.dir + `\` + strings.Repeat("d", pathLimit),
	}
	for _, device := range []string{"CON", "con", "con.json", "PRN", "PRN.txt", "AUX.json", "aux", "NUL", "nul.txt", "Com1.json",
		"com9.json", "COM1", "LPT1", "LPT9", "lpt9.json", "COM¹", "LPT².json", "com³", "CONIN$", "conout$.txt", "NUL .json"} {
		paths = append(paths, r.file(device), r.dir+`\`+device+`\x.json`)
	}
	for _, mode := range []fileMode{modeOpen, modeSaveAs} {
		for _, path := range paths {
			_, err := chooseFile(s, mode, path)
			if e, ok := err.(*module.Error); !ok || e.Kind != errFileUnavailable.Kind {
				t.Errorf("%s %q: %v", mode, path, err)
			}
		}
	}
	if !sameJSON(t, s.view(), v) || !slices.Equal(before, keys(r.listing())) {
		t.Fatal("algo cambió", keys(r.listing()))
	}
	for name, ok := range map[string]bool{
		"a.json": true, "carreras 2026 (final).json": true, "ñandú.json": true, strings.Repeat("x", 256): true,
		strings.Repeat("ñ", 128): true, "a.b.c": true, "a\x00b": false, "a\nb": false, "a\x7fb": false,
		"a\u0085b": false, "a\u202eb": false, "a\u2067b": false, "a\u200fb": false,
		strings.Repeat("x", 257): false, strings.Repeat("ñ", 129): false, "": false, ".": false, "..": false, "a:b": false,
	} {
		if validName(name) != ok {
			t.Errorf("validName(%q)", name)
		}
	}
}

func TestSaveAs(t *testing.T) {
	r := newRoot(t)
	s := r.state()
	must[view](t)(s.open())
	_, err := pick(s, modeSaveAs, now)
	wantError(t, err, module.ErrRejected)

	s, _ = opened(t, r)
	primary := r.read(primaryName)
	draft := makeDirty(t, s)
	bytesNow := s.doc.Bytes()
	v := must[view](t)(chooseFile(s, modeSaveAs, r.file("copy.json")))
	if !bytes.Equal(r.read("copy.json"), bytesNow) || v.File.Name != "copy.json" || v.Dirty ||
		v.Revision != draft.Revision || !bytes.Equal(r.read(primaryName), primary) {
		t.Fatalf("%+v", v)
	}
	if _, err := os.Stat(r.file("copy.json.lock")); err == nil {
		t.Fatal("quedó el cerrojo en la carpeta de la persona")
	}
	must[view](t)(s.selectStrategy("native-event-1", "variant-1", v.Revision))
	must[view](t)(s.save(makeDirty(t, s).Revision))
	if !bytes.Contains(r.read("copy.json"), []byte("Unsaved")) || !bytes.Equal(r.read(primaryName), primary) {
		t.Fatal("el documento no se mudó")
	}
	// Nunca se pisa un archivo no observado, y el cerrojo ajeno se respeta.
	r.write("theirs.json", []byte("someone else's bytes"))
	r.write("theirs.json.lock", nil)
	d := makeDirty(t, s)
	_, err = chooseFile(s, modeSaveAs, r.file("theirs.json"))
	wantError(t, err, errTargetExists)
	if string(r.read("theirs.json")) != "someone else's bytes" || s.view().File.Name != "copy.json" ||
		!s.view().Dirty || s.view().Revision != d.Revision {
		t.Fatal(s.view())
	}
	if _, err := os.Stat(r.file("theirs.json.lock")); err != nil {
		t.Fatal("se quitó el cerrojo ajeno", err)
	}
	// Ni el primario desde otro documento, exista o no, escrito como sea.
	for _, path := range []string{r.primary(), r.file(strings.ToUpper(primaryName)), strings.ReplaceAll(r.primary(), `\`, "/"),
		strings.ToLower(r.primary()[:1]) + r.primary()[1:]} {
		_, err = chooseFile(s, modeSaveAs, path)
		wantError(t, err, errTargetExists)
	}
	if !bytes.Equal(r.read(primaryName), primary) {
		t.Fatal("primario pisado")
	}
	if err := os.Remove(r.primary()); err != nil {
		t.Fatal(err)
	}
	_, err = chooseFile(s, modeSaveAs, r.primary())
	wantError(t, err, errTargetExists)
	if _, err := os.Stat(r.primary()); err == nil {
		t.Fatal("primario creado")
	}
	// Un destino que no se puede crear no deja nada.
	for _, name := range []string{"folder.json", `no-existe\x.json`} {
		_ = os.Mkdir(r.file("folder.json"), 0o777)
		before := keys(r.listing())
		_, err = chooseFile(s, modeSaveAs, r.file(name))
		if e, ok := err.(*module.Error); !ok || e.Kind != errFileUnavailable.Kind && e.Kind != errTargetExists.Kind {
			t.Fatal(name, err)
		}
		if !slices.Equal(before, keys(r.listing())) || s.view().File.Name != "copy.json" || !s.view().Dirty {
			t.Fatal(name, keys(r.listing()))
		}
	}
}

func TestSaveAsTheCurrentFile(t *testing.T) {
	r := newRoot(t)
	s, _ := opened(t, r)
	draft := makeDirty(t, s)
	v := must[view](t)(chooseFile(s, modeSaveAs, r.file(strings.ToUpper(primaryName))))
	if v.Dirty || v.File.Name != primaryName || v.Revision != draft.Revision || !bytes.Equal(r.read(primaryName), s.doc.Bytes()) {
		t.Fatalf("%+v", v)
	}
	if got := must[view](t)(chooseFile(s, modeSaveAs, r.primary())); !sameJSON(t, got, v) {
		t.Fatal("un documento limpio cambió")
	}
	// Limpio, pero cambiado por otro: conflicto, no un éxito callado.
	theirs := document(t, "2.1.0", "event-5")
	r.write(primaryName, theirs)
	_, err := chooseFile(s, modeSaveAs, r.primary())
	wantError(t, err, conflictError)
	// Sucio y cambiado por otro: también.
	makeDirty(t, s)
	_, err = chooseFile(s, modeSaveAs, r.primary())
	wantError(t, err, conflictError)
	if !bytes.Equal(r.read(primaryName), theirs) {
		t.Fatal("pisado")
	}
}

func TestSaveAsKeepsThePlan(t *testing.T) {
	r := newRoot(t)
	s, v := planned(t, r)
	must[view](t)(s.edit(v.Revision, *v.Plan.ComputeID, moveAnyStop))
	before := s.view().Plan
	got := must[view](t)(chooseFile(s, modeSaveAs, r.file("copy.json")))
	if !sameJSON(t, got.Plan, before) {
		t.Fatal("el plan cambió")
	}
}

func TestNoPathOnTheWire(t *testing.T) {
	r := newRoot(t)
	s, _ := opened(t, r)
	r.write("carreras.json", document(t, "2.1.0", "event-9"))
	v := must[view](t)(chooseFile(s, modeOpen, r.file("carreras.json")))
	wire, err := marshal(v)
	if err != nil || !bytes.Contains(wire, []byte(`"file":{"name":"carreras.json"}`)) {
		t.Fatal(string(wire), err)
	}
	for _, private := range []string{r.dir, strings.ReplaceAll(r.dir, `\`, `\\`), "Temp", "PRIVATE", "1.2300", "contractVersion"} {
		if bytes.Contains(wire, []byte(private)) {
			t.Error(private)
		}
	}
}

func TestLinksAndShortNames(t *testing.T) {
	r, elsewhere := newRoot(t), newRoot(t)
	s, v := opened(t, r)
	r.write("real.json", document(t, "2.1.0", "event-9"))
	link := elsewhere.file("link")
	if out, err := exec.Command("cmd", "/C", "mklink", "/J", link, r.dir).CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
	// Quita la unión sin seguirla.
	t.Cleanup(func() { _ = os.Remove(link) })
	before := keys(r.listing())
	_, err := chooseFile(s, modeOpen, link+`\real.json`)
	wantError(t, err, errFileUnavailable)
	for _, name := range []string{`\new.json`, `\real.json`} {
		_, err = chooseFile(s, modeSaveAs, link+name)
		if e, ok := err.(*module.Error); !ok || e.Kind != errFileUnavailable.Kind && e.Kind != errTargetExists.Kind {
			t.Fatal(name, err)
		}
	}
	// El primario a través de la unión es el primario.
	if !sameFile(link+`\`+primaryName, r.primary()) || direct(link+`\x.json`) {
		t.Fatal("la unión engaña")
	}
	if !sameJSON(t, s.view(), v) || !slices.Equal(before, keys(r.listing())) {
		t.Fatal(keys(r.listing()))
	}
	// El nombre 8.3 del primario es el primario.
	long, err := windows.UTF16PtrFromString(r.primary())
	if err != nil {
		t.Fatal(err)
	}
	buffer := make([]uint16, 1024)
	n, err := windows.GetShortPathName(long, &buffer[0], uint32(len(buffer)))
	if err != nil {
		t.Fatal(err)
	}
	if short := windows.UTF16ToString(buffer[:n]); !strings.EqualFold(short, r.primary()) {
		if !sameFile(short, r.primary()) {
			t.Fatal(short)
		}
		// Sobre el documento abierto es «Guardar»; desde otro, un destino que ya existe.
		if _, err = chooseFile(s, modeSaveAs, short); err != nil || !slices.Equal(before, keys(r.listing())) {
			t.Fatal(err, keys(r.listing()))
		}
		if _, err = chooseFile(s, modeOpen, r.file("real.json")); err != nil {
			t.Fatal(err)
		}
		_, err = chooseFile(s, modeSaveAs, short)
		wantError(t, err, errTargetExists)
	}
}
