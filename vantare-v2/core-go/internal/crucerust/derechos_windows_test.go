package crucerust_test

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"vantare/core/internal/domain"
	"vantare/core/internal/license"
	"vantare/core/internal/rights"
)

const (
	rightsContext = "core-rights-v1"
	subject       = "550e8400-e29b-41d4-a716-446655440000"
	machine       = "equipo-inventado"
	epoch         = 11
	start         = 1_800_000_000 // segundos: un reloj de pared inventado
)

// signer: clave fija e inventada; solo existe en esta prueba.
var signer = ed25519.NewKeyFromSeed([]byte("vantare-cruce-clave-inventada-32"))

var keys = "prueba:" + base64.RawURLEncoding.EncodeToString(signer.Public().(ed25519.PublicKey))

// at es un instante en nanosegundos, relativo al comienzo.
func at(seconds float64) int64 { return start*1_000_000_000 + int64(seconds*1e9) }

func credential(t *testing.T, issued, expiry int64) string {
	t.Helper()
	text := func(s int64) string { return time.Unix(start+s, 0).UTC().Format(time.RFC3339) }
	c := license.CredentialV1{Version: 1, Algorithm: "Ed25519", KeyID: "prueba", Claims: license.ClaimsV1{
		Issuer: "vantare-license", Subject: subject, DeviceFingerprint: machine, IssuedAt: text(issued),
		Capabilities: []license.Capability{
			{Key: "vantare.operational.owner", PaidThrough: text(expiry)},
			{Key: "vantare.plan.pro", PaidThrough: text(expiry)},
		},
	}}
	payload, err := c.SigningBytes()
	must(t, err)
	c.Signature = base64.RawURLEncoding.EncodeToString(ed25519.Sign(signer, payload))
	data, err := json.Marshal(c)
	must(t, err)
	return string(data)
}

type segment struct {
	opened int64
	steps  []step
}

func rustSegment(t *testing.T, exe, root string, s segment) []any {
	t.Helper()
	var out []any
	run(t, exe, step{"root": root, "keys": keys, "device": machine, "opened": s.opened, "steps": s.steps}, &out)
	return out
}

func goSegment(t *testing.T, root string, s segment) []any {
	t.Helper()
	wall := func(v any) time.Time { return time.Unix(0, v.(int64)).UTC() }
	owner, err := rights.OpenOwner(root, keys, rights.Devices{Legacy: machine}, epoch, wall(s.opened))
	if err != nil {
		return []any{view(t, map[string]any{"open_error": name(err)})}
	}
	defer func() { must(t, owner.Close()) }()
	var out []any
	for _, st := range s.steps {
		now := wall(st["now"])
		tick := time.Duration(0)
		if v, ok := st["tick"].(int); ok {
			tick = time.Duration(v) * time.Millisecond
		}
		text, _ := st["credential"].(string)
		var err error
		switch st["op"] {
		case "install":
			err = owner.Install(text, now, tick)
		case "install_online":
			err = owner.InstallOnline(text, now, tick)
		case "invalidate":
			err = owner.Invalidate(now, tick)
		case "advance":
			snapshot := domain.DefaultSnapshot()
			snapshot.State.Session.ID = 47
			snapshot.Origin.Source.Kind = domain.SourceKindLive
			snapshot.State.SourceState = domain.SourceStateWaiting
			if st["live"] == true {
				snapshot.State.SourceState = domain.SourceStateLive
			}
			started := ""
			if track, ok := st["track"].(string); ok {
				snapshot.Origin.Source.Simulator = "lmu"
				snapshot.State.Session.TrackName = domain.Reliable(track)
				snapshot.State.Session.Kind = domain.Reliable(domain.SessionKind{Tag: domain.SessionKindRace})
				started = "inicio-inventado"
			}
			_, err = owner.AdvanceObservedSession(&snapshot, started, now, now, tick)
		}
		var failure any
		if err != nil {
			failure = name(err)
		}
		out = append(out, view(t, map[string]any{"error": failure, "policy": owner.Policy()}))
	}
	return out
}

var sealed = regexp.MustCompile(`crudo [0-9a-f]+`)

// instants iguala la forma de escribir una fecha: chrono pone 3, 6 o 9
// decimales y Go quita los ceros; las dos leen ambas.
func instants(v any) any {
	switch v := v.(type) {
	case map[string]any:
		for k, x := range v {
			v[k] = instants(x)
		}
	case []any:
		for i, x := range v {
			v[i] = instants(x)
		}
	case string:
		if parsed, err := time.Parse(time.RFC3339Nano, v); err == nil {
			return parsed.UTC().Format(time.RFC3339Nano)
		}
	}
	return v
}

func stored(t *testing.T, root string) []string {
	t.Helper()
	files := listing(t, root, rightsContext)
	for i, f := range files {
		if head, body, ok := strings.Cut(f, " claro "); ok {
			var v any
			must(t, decode([]byte(body), &v))
			data, err := json.Marshal(instants(v))
			must(t, err)
			files[i] = head + " claro " + string(data)
		}
	}
	return files
}

func TestRelojAlternandoNucleos(t *testing.T) {
	exe, base := binary(t, "VANTARE_CRUCE_DERECHOS")
	day := credential(t, 0, 86_400)
	short := credential(t, 1000, 2000)
	install := func(op, text string, s float64) step { return step{"op": op, "credential": text, "now": at(s)} }
	advance := func(s float64) step { return step{"op": "advance", "now": at(s)} }
	live := func(s float64) step { return step{"op": "advance", "now": at(s), "live": true, "track": "Monza"} }
	invalidate := func(s float64) step { return step{"op": "invalidate", "now": at(s)} }
	seg := func(opened float64, steps ...step) segment { return segment{at(opened), steps} }

	scenarios := map[string][]segment{
		"varias revisiones": {
			seg(0, install("install_online", day, 0), live(10), advance(20), live(30)),
			seg(40, advance(40), live(50), install("install_online", credential(t, 60, 90_000), 60)),
			seg(70, live(70), advance(80), live(90)),
			seg(100, advance(100), live(110)),
			seg(120, live(120), advance(86_500), live(90_001)),
		},
		"reloj atrasado": {
			seg(0, install("install_online", day, 0), advance(5000)),
			seg(3000, advance(3000), live(3100), install("install", day, 3100)),
			seg(4999, advance(4999.999999999), advance(5000)),
			seg(3000, install("install_online", credential(t, 3000, 90_000), 3000), advance(3001)),
			seg(5001, advance(5001)),
		},
		"atraso de 100 ns": {
			seg(0, install("install_online", day, 0), advance(100.9999999)),
			seg(100.9999998, advance(100.9999998), advance(100.9999999)),
			seg(100.9999999, advance(100.9999999), advance(101)),
			seg(100, advance(100), advance(101)),
		},
		"gracia en carrera": {
			seg(1000, install("install_online", short, 1000), live(1900)),
			seg(2500, live(2500)),
			seg(2600, advance(2600), live(2700)),
			seg(2800, live(2800)),
			seg(6000, live(6000)),
		},
		"gracia sin cortar la sesión": {
			seg(1000, install("install_online", short, 1000), live(1900)),
			seg(2500, live(2500), live(2600)),
			seg(2700, live(2700), advance(2800)),
			seg(2900, live(2900)),
		},
		"revocada": {
			seg(0, install("install_online", day, 0), invalidate(100)),
			seg(200, advance(200), install("install", day, 200), install("install_online", day, 201)),
			seg(202, install("install_online", credential(t, 50, 86_400), 202), advance(203)),
			seg(300, install("install", credential(t, 300, 86_400), 300), advance(301)),
			seg(302, install("install_online", credential(t, 302, 86_400), 302), advance(303)),
			seg(304, advance(304), live(305)),
		},
		"revocada con el reloj adelantado": {
			seg(10_000, install("install_online", credential(t, 10_000, 90_000), 10_000), invalidate(10_100)),
			seg(100, advance(100), install("install_online", credential(t, 100, 90_000), 101), advance(102)),
			seg(10_200, advance(10_200), install("install_online", credential(t, 10_200, 90_000), 10_201)),
			seg(10_300, advance(10_300)),
		},
		"emisión algo futura": {
			seg(0, install("install_online", credential(t, 200, 86_400), 0), advance(1)),
			seg(2, advance(2), live(3)),
			seg(1.5, advance(1.5), advance(3)),
			seg(4, advance(4)),
			seg(400, advance(400)),
		},
	}
	patterns := []string{"RRRRRR", "GGGGGG", "RGRGRG", "GRGRGR", "GGGRRR", "RRRGGG", "RGGGGR", "GRRRRG"}
	for label, script := range scenarios {
		t.Run(label, func(t *testing.T) {
			var baseline, baselineFiles []string
			for _, pattern := range patterns {
				root := filepath.Join(base, label, pattern)
				var results, files []string
				for i, s := range script {
					var out []any
					if pattern[i] == 'R' {
						out = rustSegment(t, exe, root, s)
					} else {
						out = goSegment(t, root, s)
					}
					for _, o := range out {
						data, err := json.Marshal(o)
						must(t, err)
						results = append(results, string(data))
					}
					// Cada patrón cifra con su azar: de la copia apartada solo cuenta que esté.
					files = append(files, sealed.ReplaceAllString(strings.Join(stored(t, root), " ; "), "crudo"))
				}
				if baseline == nil {
					baseline, baselineFiles = results, files
					for i, line := range results {
						var r struct {
							Error  *string
							Policy struct {
								State          any
								Engineer, Live bool
							}
						}
						must(t, json.Unmarshal([]byte(line), &r))
						failure := "-"
						if r.Error != nil {
							failure = *r.Error
						}
						t.Logf("paso %d: error=%s estado=%v acceso=%v", i, failure, r.Policy.State, r.Policy.Engineer)
					}
					continue
				}
				compareLines(t, label+" "+pattern+" respuestas", baseline, results)
				compareLines(t, label+" "+pattern+" archivos", baselineFiles, files)
			}
		})
	}
}

func compareLines(t *testing.T, what string, rust, got []string) {
	t.Helper()
	if slices.Equal(rust, got) {
		return
	}
	for i := range max(len(rust), len(got)) {
		a, b := "(nada)", "(nada)"
		if i < len(rust) {
			a = rust[i]
		}
		if i < len(got) {
			b = got[i]
		}
		if a != b {
			t.Errorf("%s: DIFERENCIA en %d\n  rust %s\n  este %s", what, i, a, b)
			return
		}
	}
}

func TestDerechosDanados(t *testing.T) {
	exe, base := binary(t, "VANTARE_CRUCE_DERECHOS")
	day := credential(t, 0, 86_400)
	seeded := filepath.Join(base, "semilla")
	rustSegment(t, exe, seeded, segment{at(0), []step{
		{"op": "install_online", "credential": day, "now": at(0)},
		{"op": "advance", "now": at(10), "live": true, "track": "Monza"},
	}})
	// La marca de recuperación aparece al abrir sin autoridad.
	recovering := filepath.Join(base, "recuperando")
	copyTree(t, seeded, recovering)
	must(t, os.Remove(filepath.Join(namespace(recovering, rightsContext), "authority.dpapi")))
	rustSegment(t, exe, recovering, segment{at(20), []step{}})

	after := segment{at(50), []step{
		{"op": "advance", "now": at(50)},
		{"op": "advance", "now": at(51), "live": true, "track": "Monza"},
		{"op": "install", "credential": day, "now": at(52)},
		{"op": "install_online", "credential": credential(t, 53, 86_400), "now": at(53)},
		{"op": "advance", "now": at(54)},
	}}
	for _, doc := range []struct {
		file, from string
		declared   map[string]divergence
	}{
		{"binding", seeded, declare([]string{""}, map[string]divergence{".credential repetido": repeated, ".device repetido": repeated,
			".subject repetido": repeated, ".version repetido": repeated})},
		{"authority", seeded, declare([]string{"", ".clock", ".game", ".game.identity"},
			map[string]divergence{".clock.last_seen fecha segundo 60": leap})},
		{"authority-recovery", recovering, nil},
	} {
		t.Run(doc.file, func(t *testing.T) {
			var plain []byte
			with(t, doc.from, rightsContext, func(store *license.Store) {
				data, err := store.Load(doc.file)
				must(t, err)
				plain = data
			})
			all := append(damages(), jsonDamages(t, plain)...)
			all = append(all, damage{"borrado", func(t *testing.T, path, _ string) { must(t, os.Remove(path)) }})
			var intact [2]string
			seen := map[string]bool{}
			differences := 0
			var lines []string
			for i, d := range all {
				r, g := filepath.Join(base, doc.file, fmt.Sprintf("r%d", i)), filepath.Join(base, doc.file, fmt.Sprintf("g%d", i))
				for _, root := range []string{r, g} {
					copyTree(t, doc.from, root)
				}
				target := func(root string) string { return filepath.Join(namespace(root, rightsContext), doc.file+".dpapi") }
				damageBoth(t, d, rightsContext, target(r), target(g))
				a, err := json.Marshal(rustSegment(t, exe, r, after))
				must(t, err)
				b, err := json.Marshal(goSegment(t, g, after))
				must(t, err)
				rustFiles, goFiles := stored(t, r), stored(t, g)
				if !strings.HasPrefix(d.name, "claro ") {
					t.Logf("%s · %s · rust %s · archivos %s", doc.file, d.name, short(a), kinds(rustFiles))
				}
				outcomes := [2]string{string(a) + kinds(rustFiles), string(b) + kinds(goFiles)}
				if d.name == "intacto" {
					intact = outcomes
				}
				if why, declared := doc.declared[d.name]; declared {
					seen[d.name] = true
					if !why.holds(intact, outcomes) || !strings.Contains(strings.Join(rustFiles, " "), why.keeps[0]) ||
						!strings.Contains(strings.Join(goFiles, " "), why.keeps[1]) {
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
		})
	}
}
