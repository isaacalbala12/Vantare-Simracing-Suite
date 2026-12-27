// Package crucerust_test cruza los archivos protegidos entre el Rust real y el Go
// real (#3049). Necesita los dos ejemplos compilados de `native/`; sin las
// variables con sus rutas, las pruebas se saltan. Solo datos inventados, carpetas
// temporales y un servidor en bucle local.
package crucerust_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"vantare/core/internal/ipc"
	"vantare/core/internal/jsonx"
	"vantare/core/internal/license"
	"vantare/core/internal/services"
	"vantare/core/internal/services/account"
	"vantare/core/internal/services/app"
	"vantare/core/internal/services/billing"
	"vantare/core/internal/services/bridge"
	"vantare/core/internal/services/config"
	"vantare/core/internal/services/pilot"
	"vantare/core/internal/services/report"
	"vantare/core/internal/services/roadmap"
	. "vantare/core/internal/services/servicestest"
)

type step = map[string]any

type answer struct {
	OK    any    `json:"ok"`
	Error string `json:"error"`
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// binary da la ruta del ejemplo Rust y aísla las raíces de datos de la prueba y
// de sus procesos hijos.
func binary(t *testing.T, variable string) (exe, base string) {
	t.Helper()
	exe = os.Getenv(variable)
	if exe == "" {
		t.Skip(variable + " sin definir: ruta del ejemplo Rust")
	}
	base = t.TempDir()
	t.Setenv("VANTARE_NATIVE_DATA_ROOT", base)
	t.Setenv("LOCALAPPDATA", filepath.Join(base, "local"))
	for _, name := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY"} {
		t.Setenv(name, "")
	}
	return exe, base
}

func run(t *testing.T, exe string, input, into any) {
	t.Helper()
	data, err := json.Marshal(input)
	must(t, err)
	var stderr bytes.Buffer
	command := exec.Command(exe)
	command.Stdin, command.Stderr = bytes.NewReader(data), &stderr
	out, err := command.Output()
	if err != nil {
		t.Fatalf("rust: %v\n%s", err, stderr.String())
	}
	must(t, decode(out, into))
}

func decode(data []byte, into any) error {
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	return d.Decode(into)
}

// view pasa un valor Go por su JSON de Rust para compararlo con lo que dijo Rust.
func view(t *testing.T, v any) any {
	t.Helper()
	data, err := jsonx.Marshal(v)
	must(t, err)
	var out any
	must(t, decode(data, &out))
	return out
}

func same(t *testing.T, what string, rust, golang any) {
	t.Helper()
	if !reflect.DeepEqual(rust, golang) {
		r, _ := json.Marshal(rust)
		g, _ := json.Marshal(golang)
		t.Errorf("%s: DIFERENCIA\n  rust %s\n  go   %s", what, r, g)
		return
	}
	t.Logf("%s: igual", what)
}

type rust struct {
	t    *testing.T
	exe  string
	root string
}

func (r rust) try(s step) answer {
	r.t.Helper()
	if _, ok := s["root"]; !ok {
		s["root"] = r.root
	}
	var out []answer
	run(r.t, r.exe, []step{s}, &out)
	return out[0]
}

func (r rust) ok(s step) any {
	r.t.Helper()
	a := r.try(s)
	if a.Error != "" {
		r.t.Fatalf("rust %v: %s", s["op"], a.Error)
	}
	return a.OK
}

func open(t *testing.T, root, context string) *license.Store {
	t.Helper()
	s, err := license.OpenStore(root, context)
	must(t, err)
	return s
}

// with abre, usa y cierra: el almacén es exclusivo y Rust lo necesita después.
func with(t *testing.T, root, context string, use func(*license.Store)) {
	t.Helper()
	s := open(t, root, context)
	defer func() { must(t, s.Close()) }()
	use(s)
}

func oauthFor(s *Server) account.OAuth {
	return account.OAuth{Issuer: s.URL(""), ClientID: "cliente-inventado", Redirect: "http://127.0.0.1:0/callback",
		Authorization: s.URL("authorize"), Token: s.URL("token"), Userinfo: s.URL("userinfo")}
}

func accountView(t *testing.T, a *account.Account) any {
	return view(t, map[string]any{"session": string(a.Session()), "identity": a.Identity(),
		"profile": a.Profile(), "needs_sign_in": a.NeedsSignIn()})
}

func tokens(n string) Reply {
	return Reply{200, `{"access_token":"acceso-` + n + `","refresh_token":"renovacion-` + n + `","expires_in":600,"token_type":"Bearer"}`}
}

var user = Reply{200, `{"sub":"usuario_inventado","name":"Piloto Inventado <&> ñ \u2028"}`}

func goLogin(t *testing.T, a *account.Account, h *services.Http, store *license.Store, now uint64) {
	t.Helper()
	link, err := a.BeginLogin()
	must(t, err)
	redirect, err := url.Parse(link.Query().Get("redirect_uri"))
	must(t, err)
	conn, err := net.Dial("tcp", redirect.Host)
	must(t, err)
	defer conn.Close()
	fmt.Fprintf(conn, "GET /callback?state=%s&code=codigo-inventado HTTP/1.1\r\nHost: localhost\r\n\r\n", link.Query().Get("state"))
	var exchange *account.Exchange
	for exchange == nil {
		exchange, err = a.PollLogin()
		must(t, err)
	}
	completion, err := exchange.Run(h, now)
	must(t, err)
	must(t, a.Complete(completion, store))
}

func discovery(s *Server) Reply {
	o := oauthFor(s)
	return Reply{200, fmt.Sprintf(`{"issuer":%q,"authorization_endpoint":%q,"token_endpoint":%q,"userinfo_endpoint":%q,"code_challenge_methods_supported":["S256"]}`,
		o.Issuer, o.Authorization, o.Token, o.Userinfo)}
}

func TestSesionPerfilYDescubrimiento(t *testing.T) {
	exe, base := binary(t, "VANTARE_CRUCE_SERVICES")
	server, h := Start(t), HTTP(t)
	r := rust{t, exe, filepath.Join(base, "raiz")}
	ctx := "v1|" + server.URL("") + "|cliente-inventado|nightly|" + server.URL("")
	oauth := oauthFor(server)
	s := func(op string) step {
		return step{"op": op, "context": ctx, "oauth": oauth, "now": 1000}
	}
	restore := func(store *license.Store) *account.Account {
		a, err := account.RestoreAt(oauth, store, 1_000_000)
		must(t, err)
		return a
	}
	check := func(name string) {
		t.Helper()
		written := r.ok(s("account_state"))
		with(t, r.root, ctx, func(store *license.Store) { same(t, name, written, accountView(t, restore(store))) })
	}

	server.Script(tokens("rust"), user)
	r.ok(s("account_login"))
	check("account+account-profile · Rust escribe, Go lee")
	with(t, r.root, ctx, func(store *license.Store) {
		a := restore(store)
		bearer, err := a.Bearer(1000)
		must(t, err)
		if bearer != "acceso-rust" {
			t.Error("Go no recupera el token que escribió Rust")
		}
		must(t, a.RequireSignIn(store))
	})
	check("account NeedsSignIn · Go escribe, Rust lee")
	server.Script(tokens("go"), user)
	with(t, r.root, ctx, func(store *license.Store) { goLogin(t, restore(store), h, store, 1000) })
	check("account SignedIn+perfil · Go escribe, Rust lee")
	with(t, r.root, ctx, func(store *license.Store) { must(t, restore(store).Logout(store)) })
	check("account SignedOut · Go escribe, Rust lee")
	server.Script(tokens("rust-2"), user)
	r.ok(s("account_login"))
	r.ok(s("account_logout"))
	check("account SignedOut · Rust escribe, Go lee")

	issuer, redirect := server.Base, "http://127.0.0.1:0/callback"
	readOAuth := func(name string) {
		t.Helper()
		written := r.ok(s("oauth_read"))
		with(t, r.root, ctx, func(store *license.Store) {
			var o account.OAuth
			u, err := services.ParseURL(redirect)
			must(t, err)
			found, err := services.Recover(store, "oauth-metadata", 1, &o, func() bool { return o.Matches(issuer, oauth.ClientID, u) })
			must(t, err)
			if !found {
				t.Errorf("%s: Go no la da por válida", name)
				return
			}
			same(t, name, written, view(t, map[string]any{"read": "value", "value": o}))
		})
	}
	server.Script(discovery(server))
	r.ok(step{"op": "discover", "context": ctx, "issuer": server.URL(""), "client": oauth.ClientID, "redirect": redirect})
	readOAuth("oauth-metadata · Rust escribe, Go lee")
	server.Script(discovery(server))
	with(t, r.root, ctx, func(store *license.Store) {
		u, err := services.ParseURL(redirect)
		must(t, err)
		discovered, err := account.Discover(h, issuer, oauth.ClientID, u)
		must(t, err)
		must(t, store.Save("oauth-metadata", discovered))
	})
	readOAuth("oauth-metadata · Go escribe, Rust lee")
}

func TestIntentoDeCompra(t *testing.T) {
	exe, base := binary(t, "VANTARE_CRUCE_SERVICES")
	server, h := Start(t), HTTP(t)
	r := rust{t, exe, filepath.Join(base, "raiz")}
	ctx := "v1|compra"
	oauth := oauthFor(server)
	server.Script(tokens("compra"), user)
	r.ok(step{"op": "account_login", "context": ctx, "oauth": oauth, "now": 1000})
	checkout := Reply{200, `{"url":"https://sandbox.polar.sh/checkout/inventado","reused":false}`}
	buy := func(who string, product ipc.BillingProduct) string {
		t.Helper()
		server.Script(checkout)
		if who == "rust" {
			r.ok(step{"op": "purchase", "context": ctx, "oauth": oauth, "supabase": server.URL(""), "product": product, "now": 1000})
		} else {
			with(t, r.root, ctx, func(store *license.Store) {
				a, err := account.RestoreAt(oauth, store, 1)
				must(t, err)
				_, err = billing.Purchase(h, config.BuildConfig{Supabase: server.Base, AnonKey: "publica-inventada"}, a, 1000, store, product, "sandbox")
				must(t, err)
			})
		}
		requests := server.Requests()
		var body struct{ AttemptID string }
		must(t, json.Unmarshal([]byte(requests[len(requests)-1].Body), &body))
		return body.AttemptID
	}
	same(t, "buy-* · Rust escribe, Go reutiliza el intento", buy("rust", "pro_monthly"), buy("go", "pro_monthly"))
	same(t, "buy-* · Go escribe, Rust reutiliza el intento", buy("go", "pro_annual"), buy("rust", "pro_annual"))
}

func publication(title string) string {
	return `[{"id":"550e8400-e29b-41d4-a716-446655440009","published_at":"2026-12-01T10:00:00Z","document":{"schemaVersion":2,"items":[{"id":"550e8400-e29b-41d4-a716-446655440001","section":"now","title":{"es":"` +
		title + `","en":"","pt":"","it":""},"body":{"es":"Texto <&> ñ","en":"","pt":"","it":""},"area":"Hub","version":null,"dueDate":null}]}}]`
}

func TestRoadmap(t *testing.T) {
	exe, base := binary(t, "VANTARE_CRUCE_SERVICES")
	server, h := Start(t), HTTP(t)
	r := rust{t, exe, filepath.Join(base, "raiz")}
	ctx := "roadmap-v1|inventado|nightly"
	read := func(name string) {
		t.Helper()
		written := r.ok(step{"op": "roadmap_state", "context": ctx, "now": 1000})
		with(t, r.root, ctx, func(store *license.Store) {
			cached, err := roadmap.Restore(store, 1_000_000)
			must(t, err)
			same(t, name, written, view(t, map[string]any{"publication": cached.Publication(), "fetched_at": cached.FetchedAt()}))
		})
	}
	server.Script(Reply{200, publication("Carrera")})
	r.ok(step{"op": "roadmap_refresh", "context": ctx, "supabase": server.URL(""), "now": 1000})
	read("roadmap · Rust escribe, Go lee")
	server.Script(Reply{200, publication("Carrera dos <&>")})
	with(t, r.root, ctx, func(store *license.Store) {
		cached, err := roadmap.Restore(store, 1_000_000)
		must(t, err)
		must(t, cached.Refresh(h, server.Base, "publica-inventada", 2000, store))
	})
	read("roadmap · Go escribe, Rust lee")
}

func TestPerfilDePiloto(t *testing.T) {
	exe, base := binary(t, "VANTARE_CRUCE_SERVICES")
	r := rust{t, exe, filepath.Join(base, "raiz")}
	// El emisor y el usuario forman el contexto: cubren el escapado de ambos JSON.
	for _, who := range [][2]string{{"", ""}, {"https://emisor.invalid/", "usuario <&> ñ \u2028 \"comillas\""}} {
		issuer, subject := who[0], who[1]
		ctx, err := pilot.Context(issuer, subject)
		must(t, err)
		s := func(op string, extra step) step {
			out := step{"op": op}
			if issuer != "" {
				out["issuer"], out["subject"] = issuer, subject
			}
			for k, v := range extra {
				out[k] = v
			}
			return out
		}
		local := func(use func(*pilot.Local)) {
			t.Helper()
			store := open(t, r.root, ctx)
			l, err := pilot.Open(store)
			must(t, err)
			defer l.Close()
			use(l)
		}
		profile := json.RawMessage(`{"public_name":"Inventado <&>","description":"ñ \u2028 fin","country":"ES","simulators":["lmu"],"favorite_car":"","favorite_team":"","photo":null,` +
			`"campo_futuro":{"z":1,"a":[1.0,1e3,-0,0.1,12345678901234567890,9223372036854775807]},"otro_futuro":1.50}`)
		r.ok(s("pilot_save", step{"profile": profile, "revision": 0}))
		written := r.ok(s("pilot_state", nil))
		local(func(l *pilot.Local) {
			same(t, "pilot-profile "+ctx[:14]+" · Rust escribe, Go lee", written, view(t, l.State()))
			next := l.State().Profile
			next.PublicName = "Desde Go"
			must(t, l.Save(next, l.State().Revision))
		})
		written = r.ok(s("pilot_state", nil))
		local(func(l *pilot.Local) {
			same(t, "pilot-profile "+ctx[:14]+" · Go escribe, Rust lee", written, view(t, l.State()))
		})
		r.ok(s("pilot_save", step{"profile": profile, "revision": 2}))
		written = r.ok(s("pilot_state", nil))
		local(func(l *pilot.Local) {
			same(t, "pilot-profile "+ctx[:14]+" · Rust continúa tras Go", written, view(t, l.State()))
		})
	}
}

var fields = ipc.ReportFields{ActionText: "inventado <&> ñ", ExpectedText: "inventado dos", ObservedText: "inventado \u2028 tres", ContextText: "inventado cuatro", Module: "hub"}

const accountID = "15350000-0000-0000-0000-000000000002"

func granted() Reply {
	return Reply{200, `{"version":1,"account_id":"` + accountID + `","data_access_token":"datos-inventados","expires_at":1200}`}
}

var receipt = Reply{200, `[{"report_id":"18960000-0000-4000-8000-000000000001","report_state":"received","idempotent":false,"created_at":"2026-10-14T00:00:00Z"}]`}

func TestBorradorCapturasEIntento(t *testing.T) {
	exe, base := binary(t, "VANTARE_CRUCE_SERVICES")
	server, h := Start(t), HTTP(t)
	r := rust{t, exe, filepath.Join(base, "raiz")}
	ctx, accountCtx := "report-v1|inventado|nightly", "v1|informe"
	oauth := oauthFor(server)
	s := func(op string, extra step) step {
		out := step{"op": op, "context": ctx, "now": 1000}
		for k, v := range extra {
			out[k] = v
		}
		return out
	}
	draftIs := func(name string) {
		t.Helper()
		written := r.ok(s("draft_load", nil))
		with(t, r.root, ctx, func(store *license.Store) {
			d, err := report.LoadDraft(store)
			must(t, err)
			same(t, name, written, view(t, d))
		})
	}
	r.ok(s("draft_save", step{"fields": view(t, fields)}))
	draftIs("report-draft · Rust escribe, Go lee")
	other := fields
	other.ActionText = "editado en Go"
	with(t, r.root, ctx, func(store *license.Store) { _, err := report.SaveDraft(store, other); must(t, err) })
	draftIs("report-draft · Go escribe, Rust lee")

	r.ok(s("images_seed", nil))
	written := r.ok(s("images_load", nil))
	var shot string
	with(t, r.root, ctx, func(store *license.Store) {
		d, err := report.LoadDraft(store)
		must(t, err)
		images, err := report.LoadImages(store, *d)
		must(t, err)
		same(t, "report-images · Rust escribe, Go lee", written, view(t, images))
		shot = d.Screenshots[0].ID
		// Go no captura aquí: reescribe lo leído con su propio codificador de JSON.
		must(t, store.Save("report-images", images))
		must(t, store.Save("report-draft", *d))
	})
	same(t, "report-images · Go reescribe, Rust lee", written, r.ok(s("images_load", nil)))
	draftIs("report-draft con captura · Go escribe, Rust lee")
	with(t, r.root, ctx, func(store *license.Store) { _, err := report.RemoveImage(store, shot); must(t, err) })
	draftIs("report-draft sin captura · Go quita, Rust lee")

	server.Script(tokens("informe"), user)
	r.ok(step{"op": "account_login", "context": accountCtx, "oauth": oauth, "now": 1000})
	cfg := &bridge.Config{Supabase: server.Base, AnonKey: "publica-inventada"}
	var err error
	cfg.Authorize, err = services.ParseURL(server.URL("functions/v1/native-account-authorize"))
	must(t, err)
	// goReports restaura el intento y da la petición de datos autorizada.
	goReports := func(use func(*report.Reports, *bridge.Request, *license.Store)) {
		t.Helper()
		var a *account.Account
		with(t, r.root, accountCtx, func(store *license.Store) {
			a, err = account.RestoreAt(oauth, store, 1)
			must(t, err)
		})
		server.Script(granted())
		session, err := cfg.Open(h, a, 1000)
		must(t, err)
		with(t, r.root, ctx, func(store *license.Store) {
			reports, err := report.Restore(store, 1_000_000)
			must(t, err)
			use(reports, session.Request(h, cfg, a, 1000), store)
		})
	}
	environment := report.Environment{Channel: "nightly", AppVersion: "0.0.0", OSVersion: "Windows"}
	goSend := func(reply Reply) string {
		var outcome string
		goReports(func(reports *report.Reports, q *bridge.Request, store *license.Store) {
			d, err := report.LoadDraft(store)
			must(t, err)
			preview, err := reports.Prepare(q, *d, environment, nil, nil)
			if err != nil {
				outcome = "prepare:" + name(err)
				return
			}
			server.Script(reply)
			_, _, err = reports.Send(q, preview.ID, store)
			outcome = name(err)
		})
		return outcome
	}
	rustSend := func(reply Reply) any {
		server.Script(granted(), reply)
		return r.ok(s("report_send", step{"account_context": accountCtx, "oauth": oauth, "supabase": server.URL("")}))
	}
	stateIs := func(label string) {
		t.Helper()
		written := r.ok(s("report_state", nil))
		with(t, r.root, ctx, func(store *license.Store) {
			reports, err := report.Restore(store, 1_000_000)
			must(t, err)
			draft, err := reports.ConfirmedState(store)
			must(t, err)
			same(t, label, written, view(t, map[string]any{"receipt": reports.Receipt(), "draft": string(draft)}))
		})
	}
	// Rust deja un envío incierto y Go lo completa; después al revés.
	t.Logf("rust envía con 503: %v", rustSend(Reply{503, "{}"}))
	stateIs("report-attempt incierto · Rust escribe, Go lee")
	if got := goSend(receipt); got != "" {
		t.Errorf("Go no completa el intento de Rust: %s", got)
	}
	stateIs("report-attempt confirmado · Go escribe, Rust lee")
	r.ok(s("draft_save", step{"fields": view(t, fields)}))
	if got := goSend(Reply{503, "{}"}); got == "" {
		t.Error("el 503 no falló en Go")
	}
	stateIs("report-attempt incierto · Go escribe, Rust lee")
	out := rustSend(receipt)
	if m, ok := out.(map[string]any); !ok || m["receipt"] == nil {
		t.Errorf("Rust no completa el intento de Go: %v", out)
	}
	stateIs("report-attempt confirmado · Rust escribe tras Go, Go lee")
}

func name(err error) string {
	if err == nil {
		return ""
	}
	if known, ok := err.(services.Error); ok {
		return known.Name()
	}
	return err.Error()
}

func TestRetiradaDeLicenciaAntigua(t *testing.T) {
	exe, base := binary(t, "VANTARE_CRUCE_SERVICES")
	supabase, err := config.RemoteURL("https://datos.invalid")
	must(t, err)
	ctx := "license-v1|" + supabase.String() + "|nightly"
	var lists [2][]string
	for i := range lists {
		root := filepath.Join(base, fmt.Sprint(i))
		with(t, root, ctx, func(store *license.Store) {
			must(t, store.Save("license-candidate", "inventado"))
			must(t, store.Save("license-transfer-pending", "inventado"))
		})
		if i == 0 {
			rust{t, exe, root}.ok(step{"op": "app_start", "supabase": "https://datos.invalid"})
		} else {
			app.New(config.BuildConfig{Supabase: supabase, Channel: "nightly"}, root).Close()
		}
		lists[i] = listing(t, root, ctx)
	}
	// El cifrado lleva azar: se comparan los nombres que quedan.
	same(t, "license-candidate/transfer-pending · apartado al arrancar", kinds(lists[0]), kinds(lists[1]))
}

// unusualURLs: {Rust, Go}. Diferencia declarada: ningún valor compilado real usa
// rutas con «..», hosts sin codificar en ASCII ni «https:/», y no compensa imitar
// el normalizador WHATWG del crate url.
var unusualURLs = map[string][2]string{
	"https://abc.supabase.co/a/../b": {"https://abc.supabase.co/b", "https://abc.supabase.co/a/../b"},
	"https://ñandu.invalid":          {"https://xn--andu-fqa.invalid/", "https://%C3%B1andu.invalid/"},
	"https:/abc.supabase.co":         {"https://abc.supabase.co/", "rechazada"},
}

func TestContextoDeUnaURL(t *testing.T) {
	exe, base := binary(t, "VANTARE_CRUCE_SERVICES")
	r := rust{t, exe, base}
	for _, value := range []string{
		"https://abc.supabase.co", "https://abc.supabase.co/", "HTTPS://ABC.Supabase.CO", "https://abc.supabase.co:443",
		"https://abc.supabase.co:8443/ruta", " https://abc.supabase.co ", "https://clerk.vantare.app", "https://abc.clerk.accounts.dev",
		"https://abc.supabase.co/a/../b", "https://abc.supabase.co/ñ", "https://ñandu.invalid", "https://abc.supabase.co./",
		"https:/abc.supabase.co", "https://abc.supabase.co/%7Ea", "https://abc.supabase.co/a b",
	} {
		written := r.try(step{"op": "url", "url": value})
		parsed, err := config.RemoteURL(value)
		got := "rechazada"
		if err == nil {
			got = parsed.String()
		}
		want := "rechazada"
		if written.Error == "" {
			want = written.OK.(string)
		}
		expected, declared := unusualURLs[value]
		if !declared {
			expected = [2]string{want, want}
		}
		if want != expected[0] || got != expected[1] {
			t.Errorf("contexto de %q: rust=%q go=%q, se esperaba %q", value, want, got, expected)
		}
	}
}

// files copia un espacio de nombres sin su cerrojo.
func copyTree(t *testing.T, from, to string) {
	t.Helper()
	must(t, filepath.WalkDir(from, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.Name() == "owner.lock" {
			return err
		}
		rel, err := filepath.Rel(from, path)
		if err != nil {
			return err
		}
		if d.IsDir() {
			return os.MkdirAll(filepath.Join(to, rel), 0o700)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(to, rel), data, 0o600)
	}))
}

// Un proceso de la otra versión que siga vivo tiene el almacén en exclusiva.
func TestCerrojoCompartido(t *testing.T) {
	exe, base := binary(t, "VANTARE_CRUCE_SERVICES")
	r := rust{t, exe, base}
	store := open(t, base, "cerrojo")
	defer store.Close()
	same(t, "owner.lock · abierto en Go, Rust lo encuentra ocupado", "Busy", r.try(step{"op": "draft_load", "context": "cerrojo"}).Error)
}

// NeedsSignIn lo escribe la aplicación Rust real cuando el proveedor rechaza la
// renovación.
func TestSesionRechazadaEnRust(t *testing.T) {
	exe, base := binary(t, "VANTARE_CRUCE_SERVICES")
	server := Start(t)
	r := rust{t, exe, filepath.Join(base, "raiz")}
	oauth := oauthFor(server)
	ctx := "v1|" + server.URL("") + "|cliente-inventado|nightly|" + server.URL("")
	server.Script(tokens("caduca"), user)
	r.ok(step{"op": "account_login", "context": ctx, "oauth": oauth, "now": 1000})
	server.Script(discovery(server), Reply{400, `{"error":"invalid_grant"}`})
	r.ok(step{"op": "account_rejected", "issuer": server.URL(""), "client": oauth.ClientID, "redirect": oauth.Redirect, "supabase": server.URL("")})
	written := r.ok(step{"op": "account_state", "context": ctx, "oauth": oauth, "now": 1000})
	if session := written.(map[string]any)["session"]; session != "NeedsSignIn" {
		t.Fatalf("Rust no quedó en NeedsSignIn: %v", session)
	}
	with(t, r.root, ctx, func(store *license.Store) {
		a, err := account.RestoreAt(oauth, store, 1_000_000)
		must(t, err)
		same(t, "account NeedsSignIn · Rust escribe, Go lee", written, accountView(t, a))
	})
}

var operationID = regexp.MustCompile(`"op_id":"[0-9a-f-]{36}"`)

// Los dos formatos anteriores del perfil: ningún escritor actual los produce, así
// que se escribe su JSON y los dos lectores reales lo suben.
func TestPerfilDePilotoAntiguo(t *testing.T) {
	exe, base := binary(t, "VANTARE_CRUCE_SERVICES")
	profile := `{"public_name":"Antiguo <&> ñ","description":"","country":null,"simulators":["lmu"],"favorite_car":"","favorite_team":"","photo":null,"campo_futuro":{"a":1.5}}`
	state := func(pending bool) string {
		return fmt.Sprintf(`{"profile":%s,"revision":3,"remote_revision":2,"pending":%t}`, profile, pending)
	}
	attempt := func(fingerprint string, revision int) string {
		return fmt.Sprintf(`{"fingerprint":%q,"remote_revision":%d}`, fingerprint, revision)
	}
	good := strings.Repeat("a", 64)
	for label, saved := range map[string]string{
		"solo estado":              state(false),
		"solo estado pendiente":    state(true),
		"con intento":              `{"state":` + state(true) + `,"attempt":` + attempt(good, 2) + `}`,
		"intento nulo":             `{"state":` + state(true) + `,"attempt":null}`,
		"sin clave de intento":     `{"state":` + state(false) + `}`,
		"intento sin pendiente":    `{"state":` + state(false) + `,"attempt":` + attempt(good, 2) + `}`,
		"intento de otra revisión": `{"state":` + state(true) + `,"attempt":` + attempt(good, 1) + `}`,
		"huella corta":             `{"state":` + state(true) + `,"attempt":` + attempt("aa", 2) + `}`,
	} {
		t.Run(label, func(t *testing.T) {
			roots := [2]string{filepath.Join(base, label, "rust"), filepath.Join(base, label, "go")}
			for _, root := range roots {
				with(t, root, "pilot-v1|local", func(store *license.Store) {
					must(t, store.Save("pilot-profile", json.RawMessage(saved)))
				})
			}
			read := func(side int, root string) answer {
				if side == 0 {
					return rust{t, exe, root}.try(step{"op": "pilot_state"})
				}
				store := open(t, root, "pilot-v1|local")
				l, err := pilot.Open(store)
				if err != nil {
					return answer{Error: name(err)}
				}
				defer l.Close()
				return answer{OK: view(t, l.State())}
			}
			// La subida de un pendiente crea un identificador al azar.
			files := func(root string) string {
				return operationID.ReplaceAllString(strings.Join(listing(t, root, "pilot-v1|local"), " ; "), `"op_id":"#"`)
			}
			first := [2]answer{read(0, roots[0]), read(1, roots[1])}
			same(t, label+" · respuesta", first[0], first[1])
			same(t, label+" · archivo tras abrir", files(roots[0]), files(roots[1]))
			// Cada lado relee lo que subió el otro.
			same(t, label+" · Go lee lo subido por Rust", first[0], read(1, roots[0]))
			same(t, label+" · Rust lee lo subido por Go", first[1], read(0, roots[1]))
		})
	}
}
