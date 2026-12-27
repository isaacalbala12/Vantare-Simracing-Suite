package lmu

import (
	"net/http"
	"testing"
	"time"
)

type panicTransport struct{}

func (panicTransport) RoundTrip(*http.Request) (*http.Response, error) { panic("transporte") }

// Un pánico en la goroutine del REST no tira el núcleo y Close no se cuelga.
func TestAPanicInTheRestGoroutineOnlyStopsRest(t *testing.T) {
	client := newRESTClient(1)
	client.client.Transport = panicTransport{}
	p := startPoller(t.Context(), client, time.Millisecond)
	select {
	case <-p.done:
	case <-time.After(10 * time.Second):
		t.Fatal("la goroutine no terminó")
	}
	var c cache
	if p.take(time.Second, &c) {
		t.Error("sin ronda no hay dato")
	}
	p.close()
}
