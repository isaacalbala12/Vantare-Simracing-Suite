package lmu

import (
	"net/http"
	"net/http/httptest"
	"runtime"
	"testing"
	"time"
)

func allocated(f func()) uint64 {
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	f()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

// En vivo cada foto reutiliza las listas de coches y sectores.
func TestLiveObservationsReuseTheirLists(t *testing.T) {
	raw, build := frame47(t)
	live := newLive(nil).t
	if _, err := live.observe(raw, build, 0); err != nil {
		t.Fatal(err)
	}
	const rounds = 50
	bytes := allocated(func() {
		for i := range rounds {
			if _, err := live.observe(raw, build, time.Duration(i)*time.Millisecond); err != nil {
				t.Fatal(err)
			}
		}
	})
	if each := bytes / rounds; each > 4<<10 {
		t.Errorf("%d bytes por foto", each)
	}
}

// El cuerpo REST se lee siempre en el mismo búfer.
func TestRestBodiesReuseTheirBuffer(t *testing.T) {
	body := make([]byte, 64<<10)
	for i := range body {
		body[i] = ' '
	}
	body[0] = '1'
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(body) }))
	defer server.Close()
	client := testClient(server)
	defer client.client.CloseIdleConnections()
	if len(client.fetch(t.Context(), standingsPath)) != len(body) {
		t.Fatal("sin cuerpo")
	}
	const rounds = 20
	bytes := allocated(func() {
		for range rounds {
			client.fetch(t.Context(), standingsPath)
		}
	})
	if each := bytes / rounds; each > 40<<10 {
		t.Errorf("%d bytes por petición, servidor incluido", each)
	}
}
