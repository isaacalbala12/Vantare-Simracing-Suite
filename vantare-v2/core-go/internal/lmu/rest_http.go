package lmu

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"time"
)

type restClient struct {
	client http.Client
	base   string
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
	body, err := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes+1))
	if err != nil || len(body) > maxResponseBytes || !hasBody(body) {
		return nil
	}
	return body
}

type report struct {
	standings, session               []byte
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
	go func() {
		defer close(p.done)
		defer client.client.CloseIdleConnections()
		backoff := interval
		for ctx.Err() == nil {
			r := report{standingsStarted: time.Now()}
			r.standings = client.fetch(ctx, standingsPath)
			if ctx.Err() != nil {
				return
			}
			r.sessionStarted = time.Now()
			r.session = client.fetch(ctx, sessionPath)
			select {
			case <-p.latest:
			default:
			}
			p.latest <- r
			if r.standings != nil && r.session != nil {
				backoff = interval
			} else {
				backoff = min(backoff*2, 2*time.Second)
			}
			timer := time.NewTimer(backoff)
			select {
			case <-timer.C:
			case <-ctx.Done():
				timer.Stop()
				return
			}
		}
	}()
	return p
}

func (p *poller) take(now time.Duration, c *cache) bool {
	select {
	case r := <-p.latest:
		// Las dos marcas pasan al reloj del núcleo desde el mismo instante.
		received := time.Now()
		started := func(at time.Time) time.Duration { return max(0, now-received.Sub(at)) }
		standings := r.standings != nil && c.acceptStandings(r.standings, started(r.standingsStarted)) == nil
		session := r.session != nil && c.acceptSession(r.session, started(r.sessionStarted)) == nil
		return standings || session
	default:
		return false
	}
}

func (p *poller) close() { p.stop(); <-p.done }
