package lmu

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
	"time"
)

// El bucle principal solo recoge la ronda: decodificar 47 coches es cosa de la
// goroutine del REST.
func TestTakingARoundDoesNotDecodeOnTheMainLoop(t *testing.T) {
	rows := make([]string, 47)
	for i := range rows {
		rows[i] = fmt.Sprintf(`{"slotID":%d,"carNumber":"%d","vehicleName":"Car","ignored":{"a":[1.5,2.5,3.5]}}`, i, i)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == standingsPath {
			_, _ = w.Write([]byte("[" + strings.Join(rows, ",") + "]"))
		} else {
			_, _ = w.Write([]byte(`{"session":"RACE1"}`))
		}
	}))
	defer server.Close()
	p := startPoller(t.Context(), testClient(server), time.Hour)
	defer p.close()
	waitFor(t, func() bool { return len(p.latest) == 1 })
	var c cache
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	took := p.take(time.Hour, &c)
	runtime.ReadMemStats(&after)
	if !took || len(c.standings) != 47 || c.session == nil {
		t.Fatalf("ronda: %v %d", took, len(c.standings))
	}
	if n := after.Mallocs - before.Mallocs; n > 50 {
		t.Errorf("recoger la ronda reservó %d veces", n)
	}
}

// Límites del recorrido propio frente a serde_json.
func TestRestWalkerFollowsSerdeLimits(t *testing.T) {
	nested := func(levels int) string {
		return `[{"slotID":1,"carNumber":"7","x":` + strings.Repeat("[", levels) + strings.Repeat("]", levels) + `}]`
	}
	cases := []struct {
		name, body string
		ok         bool
	}{
		{"127 niveles", nested(125), true},
		{"128 niveles", nested(126), false},
		{"entero de 400 cifras ignorado", `[{"x":1` + strings.Repeat("0", 400) + `}]`, false},
		{"clave y bandera escapadas", `[{"slot\u0049D":1,"carNumber":"\u0037","flag":"\u0047REEN"}]`, true},
	}
	for _, tc := range cases {
		rows, err := decodeStandings([]byte(tc.body))
		if tc.ok != (err == nil) || tc.ok && rows[1].number != "7" {
			t.Errorf("%s: %v %+v", tc.name, err, rows)
		}
	}
}
