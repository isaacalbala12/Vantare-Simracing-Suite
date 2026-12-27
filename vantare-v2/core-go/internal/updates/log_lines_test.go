package updates

import (
	"fmt"
	"os"
	"os/user"
	"strings"
	"testing"
	"time"
)

func TestRepeatedLinesAreSummed(t *testing.T) {
	now := time.Date(2026, 12, 24, 15, 0, 0, 0, time.UTC)
	for name, lines := range map[string][]string{
		"seguidas":   {"se ha perdido la lectura 12"},
		"alternando": {"1766 Live->Stale seq=1", "1767 Stale->Live seq=2"},
	} {
		t.Run(name, func(t *testing.T) {
			var d lineDigest
			written, hidden := 0, 0
			// Un día entero, treinta por segundo.
			for i := range 24 * 3600 * 30 {
				at := now.Add(time.Duration(i) * time.Second / 30)
				for _, out := range d.add(fmt.Sprintf("%s %d", lines[i%len(lines)], i), at) {
					var n int
					if _, err := fmt.Sscanf(out, "(repetida %d veces más)", &n); err == nil {
						hidden += n
					} else {
						hidden++
					}
					written++
				}
			}
			for _, out := range d.flush() {
				var n int
				fmt.Sscanf(out, "(repetida %d veces más)", &n)
				hidden += n
			}
			if written > 100 || hidden != 24*3600*30 {
				t.Fatalf("%d líneas al día y %d contadas de %d", written, hidden, 24*3600*30)
			}
		})
	}
}

func TestALineThatStopsIsShownAgain(t *testing.T) {
	now := time.Now()
	var d lineDigest
	for range 50 {
		d.add("a", now)
	}
	if out := d.expire(now.Add(firstWindow)); len(out) != 1 || out[0] != "(repetida 40 veces más) a" {
		t.Fatal(out)
	}
	// Dos plazos callada: vuelve a ser nueva.
	if out := d.expire(now.Add(4 * time.Minute)); len(out) != 0 || len(d.seen) != 0 {
		t.Fatal(out, d.seen)
	}
	if out := d.add("a", now.Add(5*time.Minute)); len(out) != 1 {
		t.Fatal(out)
	}
	for i := range 3 * knownLines { // muchas distintas no ocupan sin fin
		d.add(strings.Repeat("b", i+1), now)
	}
	if len(d.seen) > knownLines {
		t.Fatal(len(d.seen))
	}
}

func TestTheLogHasNoPersonalData(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	me, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	name := me.Username[strings.LastIndexByte(me.Username, '\\')+1:]
	rules := personal(func(string) string { return `C:\Users\PERSON~1` })
	for line, want := range map[string]string{
		"open " + home + `\x.json: falta`:           `open %USERPROFILE%\x.json: falta`,
		strings.ToUpper(home) + "/a":                "%USERPROFILE%/a",
		strings.ReplaceAll(home, `\`, `\\`) + `\\a`: `%USERPROFILE%\\a`,
		home:                                                 "%USERPROFILE%",
		`c:\users\person~1\AppData`:                          `%USERPROFILE%\AppData`,
		`D:\Users\otra persona\a`:                            `D:\Users\%USERNAME%\a`,
		"de " + name + " " + name + ".":                      "de %USERNAME% %USERNAME%.",
		"cuenta ana.p+x@ejemplo.com fuera":                   "cuenta <correo> fuera",
		"Authorization: Bearer abc.def":                      "Authorization: Bearer <clave>",
		"x eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxIn0.abc-_1 y":    "x <clave> y",
		`{"refresh_token":"abc123","n":1}`:                   `{"refresh_token":"<clave>","n":1}`,
		"golang.org/x/sys@v0.30.0/windows/x.go:12":           "golang.org/x/sys@v0.30.0/windows/x.go:12",
		"2026/12/24 15:04:05 vantare: Hub en marcha (pid 7)": "vantare: Hub en marcha (pid 7)",
		`C:\Program Files\Vantare\a.exe`:                     `C:\Program Files\Vantare\a.exe`,
	} {
		if got := clean(line, rules); got != want {
			t.Errorf("%q -> %q, se esperaba %q", line, got, want)
		}
	}
}
