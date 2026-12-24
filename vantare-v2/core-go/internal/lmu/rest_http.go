package lmu

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"time"

	"vantare/core/internal/guard"
)

type restClient struct {
	client http.Client
	base   string
	body   bytes.Buffer // se reutiliza: cada cuerpo vale hasta la siguiente petición
}

func newRESTClient(port uint16) *restClient {
	return &restClient{base: fmt.Sprintf("http://127.0.0.1:%d", port), client: http.Client{
		Transport:     &http.Transport{MaxResponseHeaderBytes: 64 << 10},
		Timeout:       750 * time.Millisecond,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func (c *restClient) fetch(ctx context.Context, path string) []byte {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+path, nil)
	if err != nil {
		return nil
	}
	response, err := c.client.Do(request)
	if err != nil {
		return nil
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil
	}
	c.body.Reset()
	_, err = c.body.ReadFrom(io.LimitReader(response.Body, maxResponseBytes+1))
	body := c.body.Bytes()
	if err != nil || len(body) > maxResponseBytes || !hasBody(body) {
		return nil
	}
	return body
}

// report es una ronda ya decodificada: nil es un endpoint sin dato utilizable.
type report struct {
	standings                        map[int32]carNumber
	session                          *sessionInfo
	standingsStarted, sessionStarted time.Time
}

type poller struct {
	latest chan report
	stop   context.CancelFunc
	done   chan struct{}
}

func startPoller(ctx context.Context, client *restClient, interval time.Duration) *poller {
	ctx, stop := context.WithCancel(ctx)
	p := &poller{latest: make(chan report, 1), stop: stop, done: make(chan struct{})}
	// Si cae, el REST caduca por edad y la SHM sigue dando fotos.
	guard.Go("REST de LMU", func() {
		defer close(p.done)
		defer client.client.CloseIdleConnections()
		backoff := interval
		for ctx.Err() == nil {
			// Decodificar aquí y no en el bucle: 47 coches no esperan a la foto.
			r := report{standingsStarted: time.Now()}
			standings := client.fetch(ctx, standingsPath)
			if rows, err := decodeStandings(standings); err == nil {
				r.standings = rows
			}
			complete := standings != nil
			if ctx.Err() != nil {
				return
			}
			r.sessionStarted = time.Now()
			session := client.fetch(ctx, sessionPath)
			if info, err := decodeSession(session); err == nil {
				r.session = &info
			}
			complete = complete && session != nil
			select {
			case <-p.latest:
			default:
			}
			p.latest <- r
			backoff = nextWait(backoff, interval, complete)
			timer := time.NewTimer(backoff)
			select {
			case <-timer.C:
			case <-ctx.Done():
				timer.Stop()
				return
			}
		}
	})
	return p
}

// nextWait dobla la espera, hasta 2 s, mientras falte algún endpoint.
func nextWait(current, interval time.Duration, complete bool) time.Duration {
	if complete {
		return interval
	}
	return min(current*2, 2*time.Second)
}

func (p *poller) take(now time.Duration, c *cache) bool {
	select {
	case r := <-p.latest:
		// Las dos marcas pasan al reloj del núcleo desde el mismo instante.
		received := time.Now()
		started := func(at time.Time) time.Duration { return max(0, now-received.Sub(at)) }
		if r.standings != nil {
			c.standings, c.standingsAt = r.standings, started(r.standingsStarted)
		}
		if r.session != nil {
			c.session, c.sessionAt = r.session, started(r.sessionStarted)
		}
		return r.standings != nil || r.session != nil
	default:
		return false
	}
}

func (p *poller) close() { p.stop(); <-p.done }
