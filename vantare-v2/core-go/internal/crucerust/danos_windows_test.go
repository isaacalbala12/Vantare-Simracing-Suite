package crucerust_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"

	"vantare/core/internal/ipc"
	"vantare/core/internal/license"
	"vantare/core/internal/services"
	"vantare/core/internal/services/account"
	"vantare/core/internal/services/billing"
	"vantare/core/internal/services/bridge"
	"vantare/core/internal/services/config"
	"vantare/core/internal/services/pilot"
	"vantare/core/internal/services/report"
	"vantare/core/internal/services/roadmap"
	. "vantare/core/internal/services/servicestest"
)

func namespace(root, context string) string {
	return filepath.Join(root, fmt.Sprintf("%x", sha256.Sum256([]byte(context))))
}

var archived = regexp.MustCompile(`-\d+-[0-9a-f]{64}\.corrupto$`)

// listing describe un espacio de nombres: nombre (sin fecha ni azar) y contenido,
// en claro si se puede descifrar o por huella si es la copia apartada.
func listing(t *testing.T, root, context string) []string {
	t.Helper()
	dir := namespace(root, context)
	entries, err := os.ReadDir(dir)
	must(t, err)
	var out []string
	with(t, root, context, func(store *license.Store) {
		for _, e := range entries {
			file := e.Name()
			if file == "owner.lock" {
				continue
			}
			if e.IsDir() {
				out = append(out, file+" carpeta")
				continue
			}
			content := ""
			if base, ok := strings.CutSuffix(file, ".dpapi"); ok {
				if plain, err := store.Load(base); err == nil {
					var v any
					if decode(plain, &v) == nil {
						sorted, _ := json.Marshal(v)
						content = "claro " + string(sorted)
					}
				}
			}
			if content == "" {
				raw, err := os.ReadFile(filepath.Join(dir, file))
				must(t, err)
				content = fmt.Sprintf("crudo %x", sha256.Sum256(raw))[:22]
			}
			out = append(out, archived.ReplaceAllString(file, "-#.corrupto")+" "+content)
		}
	})
	slices.Sort(out)
	return out
}

func protect(t *testing.T, plain []byte, context string) []byte {
	t.Helper()
	entropy := []byte(context)
	input := windows.DataBlob{Size: uint32(len(plain)), Data: unsafe.SliceData(plain)}
	if len(plain) == 0 {
		input.Data = new(byte)
	}
	salt := windows.DataBlob{Size: uint32(len(entropy)), Data: &entropy[0]}
	var output windows.DataBlob
	must(t, windows.CryptProtectData(&input, nil, &salt, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &output))
	defer windows.LocalFree(windows.Handle(uintptr(unsafe.Pointer(output.Data))))
	return bytes.Clone(unsafe.Slice(output.Data, int(output.Size)))
}

type damage struct {
	name  string
	apply func(t *testing.T, path, context string)
}

func rewrite(change func([]byte) []byte) func(*testing.T, string, string) {
	return func(t *testing.T, path, _ string) {
		data, err := os.ReadFile(path)
		must(t, err)
		must(t, os.WriteFile(path, change(data), 0o600))
	}
}

func flip(at int) func([]byte) []byte {
	return func(b []byte) []byte {
		i := at
		if i < 0 {
			i += len(b)
		}
		b[i] ^= 0x40
		return b
	}
}

// Daños del archivo cifrado. La cabecera de un blob DPAPI es versión(4),
// proveedor(16), versión de clave(4) y clave maestra(16): cambiar la clave
// maestra es lo que ve quien abre el archivo de otro usuario.
func damages() []damage {
	return []damage{
		{"intacto", func(*testing.T, string, string) {}},
		{"truncado a la mitad", rewrite(func(b []byte) []byte { return b[:len(b)/2] })},
		{"truncado a 10 bytes", rewrite(func(b []byte) []byte { return b[:10] })},
		{"sin el último byte", rewrite(func(b []byte) []byte { return b[:len(b)-1] })},
		{"vacío", rewrite(func([]byte) []byte { return nil })},
		{"basura", rewrite(func([]byte) []byte { return []byte("no es dpapi") })},
		{"bit cambiado en medio", rewrite(func(b []byte) []byte { return flip(len(b) / 2)(b) })},
		{"bit cambiado al final", rewrite(flip(-1))},
		{"versión de blob", rewrite(flip(0))},
		{"otro proveedor", rewrite(flip(5))},
		{"otro usuario (clave maestra ajena)", rewrite(flip(25))},
		{"más de 2 MiB", rewrite(func(b []byte) []byte { return append(b, make([]byte, 2<<20)...) })},
		{"relleno detrás", rewrite(func(b []byte) []byte { return append(b, "cola"...) })},
		{"otra entropía", func(t *testing.T, path, context string) {
			must(t, os.WriteFile(path, protect(t, []byte(`{}`), context+"|ajeno"), 0o600))
		}},
		{"carpeta en su sitio", func(t *testing.T, path, _ string) {
			must(t, os.Remove(path))
			must(t, os.Mkdir(path, 0o700))
		}},
	}
}

// damageBoth daña una copia y deja en la otra exactamente lo mismo: el cifrado
// lleva azar y no puede aplicarse dos veces.
func damageBoth(t *testing.T, d damage, context, first, second string) {
	t.Helper()
	d.apply(t, first, context)
	switch info, err := os.Stat(first); {
	case err != nil:
		must(t, os.Remove(second))
	case info.IsDir():
		must(t, os.Remove(second))
		must(t, os.Mkdir(second, 0o700))
	default:
		data, err := os.ReadFile(first)
		must(t, err)
		must(t, os.WriteFile(second, data, 0o600))
	}
}

// Árbol JSON que conserva el orden de las claves.
type pair struct {
	key   string
	value any
}
type object []pair

func parse(d *json.Decoder) any {
	token, _ := d.Token()
	switch token {
	case json.Delim('{'):
		o := object{}
		for d.More() {
			key, _ := d.Token()
			o = append(o, pair{key.(string), parse(d)})
		}
		d.Token()
		return o
	case json.Delim('['):
		a := []any{}
		for d.More() {
			a = append(a, parse(d))
		}
		d.Token()
		return a
	}
	return token
}

func render(v any) string {
	switch v := v.(type) {
	case object:
		parts := make([]string, len(v))
		for i, p := range v {
			parts[i] = render(p.key) + ":" + render(p.value)
		}
		return "{" + strings.Join(parts, ",") + "}"
	case []any:
		parts := make([]string, len(v))
		for i, e := range v {
			parts[i] = render(e)
		}
		return "[" + strings.Join(parts, ",") + "]"
	case json.RawMessage:
		return string(v)
	}
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	_ = e.Encode(v)
	return strings.TrimSuffix(b.String(), "\n")
}

type mutation struct {
	name string
	doc  any
}

var date = regexp.MustCompile(`^(\d{4}-\d\d-\d\d)T(\d\d:\d\d):(\d\d)(\.\d+)?(Z|\+00:00)$`)

func raw(s string) json.RawMessage { return json.RawMessage(s) }

func mutations(v any, path string) []mutation {
	var out []mutation
	add := func(name string, doc any) { out = append(out, mutation{path + name, doc}) }
	switch v := v.(type) {
	case object:
		add(" campo de más", append(slices.Clone(v), pair{"zz_futuro", raw("1")}))
		values := make([]any, len(v))
		for i := range v {
			values[i] = v[i].value
		}
		add(" objeto como lista", values)
		add(" objeto como lista y uno de más", append(slices.Clone(values), raw("1")))
		for i, p := range v {
			with := func(value any) object {
				c := slices.Clone(v)
				c[i].value = value
				return c
			}
			key := "." + p.key
			add(key+" ausente", slices.Delete(slices.Clone(v), i, i+1))
			add(key+" null", with(nil))
			add(key+" repetido", append(slices.Clone(v), p))
			renamed := slices.Clone(v)
			renamed[i].key = strings.ToUpper(p.key[:1]) + p.key[1:]
			add(key+" en mayúscula", renamed)
			switch value := p.value.(type) {
			case string:
				add(key+" número", with(raw("1")))
				add(key+" cadena vacía", with(""))
				if m := date.FindStringSubmatch(value); m != nil {
					head, frac := m[1]+"T"+m[2], m[3]+m[4]
					for label, text := range map[string]string{
						"con espacio": m[1] + " " + m[2] + ":" + frac + "Z", "minúsculas": m[1] + "t" + m[2] + ":" + frac + "z",
						"+00:00": head + ":" + frac + "+00:00", "otra zona": head + ":" + frac + "+02:00",
						"zona sin dos puntos": head + ":" + frac + "+0000", "coma decimal": head + ":" + m[3] + ",5Z",
						"diez decimales": head + ":" + m[3] + ".1234567891Z", "segundo 60": head + ":60Z",
						"sin zona": head + ":" + frac, "sin segundos": head + "Z", "menos cero": head + ":" + frac + "-00:00",
					} {
						add(key+" fecha "+label, with(text))
					}
				}
			case json.Number:
				add(key+" cadena", with(value.String()))
				add(key+" decimal", with(raw(value.String()+".0")))
				add(key+" exponente", with(raw(value.String()+"e0")))
				add(key+" negativo", with(raw("-1")))
				add(key+" menos cero", with(raw("-0")))
				add(key+" 256", with(raw("256")))
				add(key+" 2^32", with(raw("4294967296")))
				add(key+" 2^64", with(raw("18446744073709551616")))
			case bool:
				add(key+" número", with(raw("1")))
				add(key+" cadena", with(fmt.Sprint(value)))
			case object:
				add(key+" lista vacía", with([]any{}))
			case []any:
				add(key+" objeto vacío", with(object{}))
				add(key+" lista vacía", with([]any{}))
			}
			for _, m := range mutations(p.value, path+key) {
				out = append(out, mutation{m.name, with(m.doc)})
			}
		}
	case []any:
		if len(v) > 0 {
			for _, m := range mutations(v[0], path+"[0]") {
				c := slices.Clone(v)
				c[0] = m.doc
				out = append(out, mutation{m.name, c})
			}
		}
	}
	return out
}

// jsonDamages altera el claro y lo vuelve a proteger con la entropía correcta.
func jsonDamages(t *testing.T, plain []byte) []damage {
	d := json.NewDecoder(bytes.NewReader(plain))
	d.UseNumber()
	whole := string(plain)
	texts := map[string]string{
		"null": "null", "[]": "[]", "{}": "{}", "vacío": "", "a medias": whole[:len(whole)/2], "número": "1",
		"cola basura": whole + "x", "cola de espacios": whole + " \r\n\t", "con BOM": "\ufeff" + whole, "dos documentos": whole + whole,
		"versión de documento 2": strings.Replace(whole, `"version":1`, `"version":2`, 1),
		"UTF-8 inválido":         strings.Replace(whole, `"`, "\"\xff", 1),
		"sustituto suelto":       strings.Replace(whole, `:"`, `:"\ud800`, 1),
		"anidamiento profundo":   strings.Repeat("[", 200) + strings.Repeat("]", 200),
	}
	for _, m := range mutations(parse(d), "") {
		texts[m.name] = render(m.doc)
	}
	var out []damage
	for name, text := range texts {
		if text == whole && name != "cola basura" {
			continue
		}
		out = append(out, damage{"claro " + name, func(t *testing.T, path, context string) {
			must(t, os.WriteFile(path, protect(t, []byte(text), context), 0o600))
		}})
	}
	slices.SortFunc(out, func(a, b damage) int { return strings.Compare(a.name, b.name) })
	return out
}

// divergence es una diferencia aceptada entre los dos lectores. Ningún escritor
// produce esos documentos: hace falta editar el claro y volver a protegerlo.
type divergence struct {
	reason string
	// holds recibe {Rust, Go} de la copia intacta y del caso dañado.
	holds func(intact, got [2]string) bool
	// keeps, si no está vacío, es lo que cada lado deja escrito.
	keeps [2]string
}

func rustOnlyAccepts(intact, got [2]string) bool { return got[0] == intact[0] && got[1] != intact[1] }

var (
	positional = divergence{reason: "serde lee una struct también como la lista de sus campos; Go solo como objeto", holds: rustOnlyAccepts}
	repeated   = divergence{reason: "el núcleo Rust lee binding antes como Value, que se queda con la última clave; Go rechaza la repetida", holds: rustOnlyAccepts}
	emptyURL   = divergence{reason: "la Url de Rust no admite vacío; Go la lee como texto y la rechaza después en Matches", holds: func(_, got [2]string) bool {
		return strings.Contains(got[0], `"read":"damaged"`) && strings.Contains(got[1], `"read":"value"`)
	}}
)

// declare monta la lista de un documento: rutas escritas como lista y otras.
// leap: chrono guarda el segundo intercalar y Go no puede representarlo: lo lee
// como el siguiente, con la misma respuesta. Ningún reloj de Windows lo produce.
var leap = divergence{reason: "segundo intercalar", holds: func(_, got [2]string) bool { return got[0] == got[1] },
	keeps: [2]string{`"last_seen":"2027-01-15T08:00:60Z"`, `"last_seen":"2027-01-15T08:01:00Z"`}}

func declare(lists []string, others map[string]divergence) map[string]divergence {
	out := map[string]divergence{}
	for _, path := range lists {
		out["claro "+path+" objeto como lista"] = positional
	}
	for label, why := range others {
		out["claro "+label] = why
	}
	return out
}

type document struct {
	file, context string
	seed          func(t *testing.T, root string)
	rust          step
	golang        func(t *testing.T, root string) (any, error)
	declared      map[string]divergence
}

func goAnswer(t *testing.T, value any, err error) answer {
	if err != nil {
		return answer{Error: name(err)}
	}
	return answer{OK: view(t, value)}
}

func compare(t *testing.T, r rust, base string, doc document) {
	seeded := filepath.Join(base, doc.file, "semilla")
	doc.seed(t, seeded)
	var plain []byte
	with(t, seeded, doc.context, func(store *license.Store) {
		data, err := store.Load(doc.file)
		must(t, err)
		plain = data
	})
	all := append(damages(), jsonDamages(t, plain)...)
	var steps []step
	for i, d := range all {
		root := filepath.Join(base, doc.file, fmt.Sprintf("r%d", i))
		copyTree(t, seeded, root)
		other := filepath.Join(base, doc.file, fmt.Sprintf("g%d", i))
		copyTree(t, seeded, other)
		damageBoth(t, d, doc.context, filepath.Join(namespace(root, doc.context), doc.file+".dpapi"),
			filepath.Join(namespace(other, doc.context), doc.file+".dpapi"))
		s := step{"root": root}
		for k, v := range doc.rust {
			s[k] = v
		}
		steps = append(steps, s)
	}
	var written []answer
	run(t, r.exe, steps, &written)
	var intact [2]string
	seen := map[string]bool{}
	differences := 0
	var lines []string
	for i, d := range all {
		root := filepath.Join(base, doc.file, fmt.Sprintf("g%d", i))
		value, err := doc.golang(t, root)
		got := goAnswer(t, value, err)
		rustFiles := listing(t, filepath.Join(base, doc.file, fmt.Sprintf("r%d", i)), doc.context)
		goFiles := listing(t, root, doc.context)
		a, _ := json.Marshal(written[i])
		b, _ := json.Marshal(got)
		if !strings.HasPrefix(d.name, "claro ") {
			t.Logf("%s · %s · rust %s · archivos %s", doc.file, d.name, short(a), kinds(rustFiles))
		}
		outcomes := [2]string{string(a) + kinds(rustFiles), string(b) + kinds(goFiles)}
		if d.name == "intacto" {
			intact = outcomes
		}
		if why, declared := doc.declared[d.name]; declared {
			seen[d.name] = true
			if !why.holds(intact, outcomes) {
				t.Errorf("%s · %s: ya no se cumple la diferencia declarada (%s)\n  rust %s\n  go   %s", doc.file, d.name, why.reason, short(a), short(b))
			}
			continue
		}
		if string(a) != string(b) || !slices.Equal(rustFiles, goFiles) {
			differences++
			lines = append(lines, fmt.Sprintf("%s · %s\n    rust %s %s\n    go   %s %s", doc.file, d.name, short(a), kinds(rustFiles), short(b), kinds(goFiles)))
		}
	}
	for label := range doc.declared {
		if !seen[label] {
			t.Errorf("%s: la diferencia declarada %q ya no corresponde a ningún caso", doc.file, label)
		}
	}
	t.Logf("%s: %d casos, %d declaradas, %d diferencias sin declarar", doc.file, len(all), len(seen), differences)
	if differences > 0 {
		t.Errorf("%s\n%s", doc.file, strings.Join(lines, "\n"))
	}
}

func short(b []byte) string {
	if len(b) > 170 {
		return string(b[:170]) + "…"
	}
	return string(b)
}

func kinds(files []string) string {
	out := make([]string, len(files))
	for i, f := range files {
		out[i], _, _ = strings.Cut(f, " ")
	}
	return "[" + strings.Join(out, " ") + "]"
}

func TestDocumentosDanados(t *testing.T) {
	exe, base := binary(t, "VANTARE_CRUCE_SERVICES")
	server, h := Start(t), HTTP(t)
	r := rust{t, exe, base}
	oauth := oauthFor(server)
	accountCtx := "v1|danos"
	login := func(t *testing.T, root string) {
		server.Script(tokens("danos"), user)
		with(t, root, accountCtx, func(store *license.Store) {
			a, err := account.RestoreAt(oauth, store, 1)
			must(t, err)
			goLogin(t, a, h, store, 1000)
		})
	}
	restoreAccount := func(t *testing.T, root string) (any, error) {
		store := open(t, root, accountCtx)
		defer store.Close()
		a, err := account.RestoreAt(oauth, store, 1_000_000)
		if err != nil {
			return nil, err
		}
		return accountView(t, a), nil
	}
	accountStep := step{"op": "account_state", "context": accountCtx, "oauth": oauth, "now": 1000}

	draftCtx := "report-v1|danos"
	seedDraft := func(t *testing.T, root string) {
		with(t, root, draftCtx, func(store *license.Store) { _, err := report.SaveDraft(store, fields); must(t, err) })
		rust{t, exe, root}.ok(step{"op": "images_seed", "context": draftCtx})
	}

	docs := []document{
		{"account", accountCtx, login, accountStep, restoreAccount, declare([]string{"", ".session", ".session.identity"}, nil)},
		{"account-profile", accountCtx, login, accountStep, restoreAccount, declare([]string{"", ".identity", ".profile"}, nil)},
		{"oauth-metadata", accountCtx, func(t *testing.T, root string) {
			with(t, root, accountCtx, func(store *license.Store) { must(t, store.Save("oauth-metadata", oauth)) })
		}, step{"op": "oauth_read", "context": accountCtx}, func(t *testing.T, root string) (any, error) {
			store := open(t, root, accountCtx)
			defer store.Close()
			var o account.OAuth
			found, damaged, err := services.ReadStrict(store, "oauth-metadata", &o)
			switch {
			case err != nil:
				return nil, err
			case !found:
				return map[string]any{"read": "missing"}, nil
			case damaged:
				return map[string]any{"read": "damaged"}, nil
			}
			return map[string]any{"read": "value", "value": o}, nil
		}, declare([]string{""}, map[string]divergence{".authorization cadena vacía": emptyURL, ".issuer cadena vacía": emptyURL,
			".redirect cadena vacía": emptyURL, ".token cadena vacía": emptyURL, ".userinfo cadena vacía": emptyURL})},
		{"roadmap", "roadmap-v1|danos", func(t *testing.T, root string) {
			server.Script(Reply{200, publication("Carrera")})
			with(t, root, "roadmap-v1|danos", func(store *license.Store) {
				must(t, new(roadmap.Roadmap).Refresh(h, server.Base, "publica-inventada", 1000, store))
			})
		}, step{"op": "roadmap_state", "context": "roadmap-v1|danos", "now": 1000}, func(t *testing.T, root string) (any, error) {
			store := open(t, root, "roadmap-v1|danos")
			defer store.Close()
			cached, err := roadmap.Restore(store, 1_000_000)
			if err != nil {
				return nil, err
			}
			return map[string]any{"publication": cached.Publication(), "fetched_at": cached.FetchedAt()}, nil
		}, declare([]string{"", ".publication", ".publication.document", ".publication.document.items[0]",
			".publication.document.items[0].body", ".publication.document.items[0].title"}, nil)},
		{"report-draft", draftCtx, seedDraft, step{"op": "draft_load", "context": draftCtx}, func(t *testing.T, root string) (any, error) {
			store := open(t, root, draftCtx)
			defer store.Close()
			return report.LoadDraft(store)
		}, declare([]string{"", ".fields", ".screenshots[0]"}, nil)},
		{"report-images", draftCtx, seedDraft, step{"op": "images_read", "context": draftCtx}, func(t *testing.T, root string) (any, error) {
			store := open(t, root, draftCtx)
			defer store.Close()
			var images []report.Screenshot
			found, damaged, err := services.ReadStrict(store, "report-images", &images)
			switch {
			case err != nil:
				return nil, err
			case !found:
				return map[string]any{"read": "missing"}, nil
			case damaged:
				return map[string]any{"read": "damaged"}, nil
			}
			return map[string]any{"read": "value", "value": images}, nil
		}, declare([]string{"[0]", "[0].preview"}, nil)},
		{"report-attempt", draftCtx, func(t *testing.T, root string) {
			with(t, root, draftCtx, func(store *license.Store) { _, err := report.SaveDraft(store, fields); must(t, err) })
			login(t, root)
			var a *account.Account
			with(t, root, accountCtx, func(store *license.Store) {
				var err error
				a, err = account.RestoreAt(oauth, store, 1)
				must(t, err)
			})
			cfg := &bridge.Config{Supabase: server.Base, AnonKey: "publica-inventada"}
			var err error
			cfg.Authorize, err = services.ParseURL(server.URL("functions/v1/native-account-authorize"))
			must(t, err)
			server.Script(granted())
			session, err := cfg.Open(h, a, 1000)
			must(t, err)
			with(t, root, draftCtx, func(store *license.Store) {
				d, err := report.LoadDraft(store)
				must(t, err)
				reports := new(report.Reports)
				q := session.Request(h, cfg, a, 1000)
				preview, err := reports.Prepare(q, *d, report.Environment{Channel: "nightly", AppVersion: "0.0.0", OSVersion: "Windows"}, nil, nil)
				must(t, err)
				server.Script(Reply{503, "{}"})
				if _, _, err := reports.Send(q, preview.ID, store); err == nil {
					t.Fatal("el 503 no falló")
				}
			})
		}, step{"op": "report_state", "context": draftCtx, "now": 1000}, func(t *testing.T, root string) (any, error) {
			store := open(t, root, draftCtx)
			defer store.Close()
			reports, err := report.Restore(store, 1_000_000)
			if err != nil {
				return nil, err
			}
			draft, err := reports.ConfirmedState(store)
			if err != nil {
				return nil, err
			}
			return map[string]any{"receipt": reports.Receipt(), "draft": string(draft)}, nil
		}, declare([]string{"", ".identity", ".payload"}, nil)},
		{"pilot-profile", "pilot-v1|local", func(t *testing.T, root string) {
			store := open(t, root, "pilot-v1|local")
			l, err := pilot.Open(store)
			must(t, err)
			defer l.Close()
			must(t, l.Save(ipc.PilotProfile{PublicName: "Inventado", Simulators: []string{"lmu"}}, 0))
		}, step{"op": "pilot_state"}, func(t *testing.T, root string) (any, error) {
			store := open(t, root, "pilot-v1|local")
			l, err := pilot.Open(store)
			if err != nil {
				return nil, err
			}
			defer l.Close()
			return l.State(), nil
		}, declare([]string{"", ".operation", ".state"}, nil)},
	}
	// El nombre del intento de compra depende de la cuenta: se descubre comprando.
	probe := filepath.Join(base, "sonda")
	buy := func(t *testing.T, root string) (any, error) {
		store := open(t, root, accountCtx)
		defer store.Close()
		a, err := account.RestoreAt(oauth, store, 1)
		if err != nil {
			return nil, err
		}
		u, err := billing.Purchase(h, config.BuildConfig{Supabase: server.Base, AnonKey: "publica-inventada"}, a, 1000, store, "pro_monthly", "sandbox")
		return map[string]any{"url": u}, err
	}
	seedBuy := func(t *testing.T, root string) {
		login(t, root)
		server.Script(Reply{500, "{}"})
		if _, err := buy(t, root); err == nil {
			t.Fatal("la compra sin servidor no falló")
		}
	}
	seedBuy(t, probe)
	files, err := filepath.Glob(filepath.Join(namespace(probe, accountCtx), "buy-*.dpapi"))
	must(t, err)
	docs = append(docs, document{strings.TrimSuffix(filepath.Base(files[0]), ".dpapi"), accountCtx, seedBuy,
		step{"op": "purchase", "context": accountCtx, "oauth": oauth, "supabase": server.URL(""), "product": "pro_monthly", "now": 1000}, buy, declare([]string{""}, nil)})

	for _, doc := range docs {
		t.Run(doc.file, func(t *testing.T) { compare(t, r, base, doc) })
	}
}
