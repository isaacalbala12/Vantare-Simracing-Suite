package updates

import (
	"fmt"
	"os"
	"os/user"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// Lo que se escribe en vantare.log: sin datos de la persona y con lo repetido
// resumido.

// rule solo se mira si la línea lleva algo de hints, en minúsculas: las
// expresiones cuestan cerca de un milisegundo en una línea larga.
type rule struct {
	hints []string
	find  *regexp.Regexp
	put   string
}

// personal son las reglas para este usuario de Windows. short da el nombre corto
// (8.3) de una carpeta, o "" si no tiene.
func personal(short func(string) string) []rule {
	var rules []rule
	home, _ := os.UserHomeDir()
	for _, folder := range []string{home, short(home)} {
		if len(folder) < 4 { // una raíz de disco no es de nadie
			continue
		}
		// Con cualquier barra, también doblada, como en JSON.
		var parts []string
		for _, part := range strings.FieldsFunc(folder, func(r rune) bool { return r == '\\' || r == '/' }) {
			parts = append(parts, regexp.QuoteMeta(part))
		}
		rules = append(rules, rule{[]string{`:\`, `:/`}, regexp.MustCompile(`(?i:` + strings.Join(parts, `[\\/]+`) + `)([^\pL\pN_]|$)`), "%USERPROFILE%${1}"})
	}
	rules = append(rules,
		rule{[]string{"users"}, regexp.MustCompile(`(?i)([a-z]:[\\/]+users[\\/]+)[^\\/"'<>|:*?]+`), "${1}%USERNAME%"},
		rule{[]string{"@"}, regexp.MustCompile(`[\w.+-]+@[\w-]+(\.[\w-]+)*\.[A-Za-z]{2,}`), "<correo>"},
		rule{[]string{"eyj"}, regexp.MustCompile(`eyJ[\w-]{10,}(\.[\w-]+)*`), "<clave>"},
		rule{[]string{"bearer"}, regexp.MustCompile(`(?i)\bbearer\s+\S+`), "Bearer <clave>"},
		rule{[]string{"token", "secret", "password", "contraseña", "api"}, regexp.MustCompile(`(?i)(token|secret|password|contraseña|api[_-]?key)("?\s*[:=]\s*"?)[^\s",;&]+`), "${1}${2}<clave>"},
	)
	if u, err := user.Current(); err == nil {
		name := u.Username[strings.LastIndexByte(u.Username, '\\')+1:]
		if len(name) > 2 && !strings.EqualFold(name, "vantare") {
			word := rule{[]string{strings.ToLower(name)}, regexp.MustCompile(`(^|[^\pL\pN_%])(?i:` + regexp.QuoteMeta(name) + `)([^\pL\pN_]|$)`), "${1}%USERNAME%${2}"}
			rules = append(rules, word, word) // dos seguidos comparten el separador
		}
	}
	return rules
}

// stamp es la hora que pone el paquete log: ya va la nuestra.
var stamp = regexp.MustCompile(`^\d{4}/\d\d/\d\d \d\d:\d\d:\d\d(\.\d+)? `)

func clean(line string, rules []rule) string {
	line = stamp.ReplaceAllString(strings.ToValidUTF8(strings.TrimRight(line, "\r\n"), "?"), "")
	lower := strings.ToLower(line)
	for _, r := range rules {
		if slices.ContainsFunc(r.hints, func(hint string) bool { return strings.Contains(lower, hint) }) {
			line = r.find.ReplaceAllString(line, r.put)
		}
	}
	return line
}

const (
	repeatsShown = 10 // de una misma línea en su primer minuto
	firstWindow  = time.Minute
	lastWindow   = time.Hour
	knownLines   = 256
)

// lineDigest deja pasar las primeras de cada línea y cuenta las demás. Dos que solo
// cambian en los números son la misma: así una que va y viene con otra también
// se resume.
type lineDigest struct{ seen map[string]*repeated }

type repeated struct {
	shown, hidden int
	last          string
	window        time.Duration
	until         time.Time
}

func maskNumbers(line string) string {
	digits := false
	return strings.Map(func(r rune) rune {
		number := r >= '0' && r <= '9'
		switch {
		case !number:
			digits = false
			return r
		case digits:
			return -1
		}
		digits = true
		return '#'
	}, line)
}

// add devuelve lo que hay que escribir al llegar line.
func (d *lineDigest) add(line string, now time.Time) []string {
	out := d.expire(now)
	key := maskNumbers(line)
	if r := d.seen[key]; r != nil {
		if r.shown < repeatsShown {
			r.shown++
			return append(out, line)
		}
		r.hidden++
		r.last = line
		return out
	}
	if len(d.seen) >= knownLines {
		out = append(out, d.flush()...)
	}
	if d.seen == nil {
		d.seen = map[string]*repeated{}
	}
	d.seen[key] = &repeated{shown: 1, window: firstWindow, until: now.Add(firstWindow)}
	return append(out, line)
}

// expire cierra las cuentas vencidas. La que no para se cuenta en plazos cada
// vez más largos; la que se ha callado vuelve a empezar.
func (d *lineDigest) expire(now time.Time) []string {
	var out []string
	for key, r := range d.seen {
		// El reloj puede haber dado un salto atrás.
		if now.Before(r.until) && r.until.Sub(now) <= r.window {
			continue
		}
		if r.hidden == 0 {
			delete(d.seen, key)
			continue
		}
		out = append(out, r.summary())
		r.window = min(2*r.window, lastWindow)
		r.hidden, r.shown, r.until = 0, repeatsShown, now.Add(r.window)
	}
	return out
}

func (d *lineDigest) flush() []string {
	var out []string
	for _, r := range d.seen {
		if r.hidden > 0 {
			out = append(out, r.summary())
		}
	}
	d.seen = nil
	return out
}

func (r *repeated) summary() string {
	return fmt.Sprintf("(repetida %d veces más) %s", r.hidden, r.last)
}

// logFilter es lo que pasa de cada línea leída, sin tocar el disco.
type logFilter struct {
	mu     sync.Mutex
	rules  []rule
	digest lineDigest
}

// cleaned limpia al salir: lo que se calla no cuesta.
func (f *logFilter) cleaned(lines []string) []string {
	for i := range lines {
		lines[i] = clean(lines[i], f.rules)
	}
	return lines
}

func (f *logFilter) add(line string, now time.Time) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.cleaned(f.digest.add(stamp.ReplaceAllString(line, ""), now))
}

func (f *logFilter) expire(now time.Time) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.cleaned(f.digest.expire(now))
}

func (f *logFilter) flush() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.cleaned(f.digest.flush())
}
