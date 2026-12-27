package lmu

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"sync/atomic"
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
	// Los daños van aparte: solo si alguien los pide, y su espera no retrasa
	// la parrilla.
	wantDamage atomic.Bool
	damage     chan damageReport
	stop       context.CancelFunc
	done       chan struct{}
}

// damageInterval es lo más a menudo que se preguntan los daños.
const damageInterval = time.Second

// damageReport es una consulta de daños; vacía, no hubo dato utilizable.
type damageReport struct {
	value   garageDamage
	started time.Time
}

func (p *poller) pollDamage(ctx context.Context, client *restClient) {
	for ctx.Err() == nil {
		wait := damageInterval / 10
		if p.wantDamage.Load() {
			// Una marca para las dos, la de la primera: ante la duda, más viejo.
			r := damageReport{started: time.Now()}
			if d, err := decodeDamage(client.fetch(ctx, damagePath)); err == nil {
				r.value = d
			}
			r.value.repairS = decodeRepair(client.fetch(ctx, repairPath))
			// De principio a principio: la respuesta lenta no envejece el dato.
			wait = max(damageInterval-time.Since(r.started), damageInterval/10)
			select {
			case <-p.damage:
			default:
			}
			p.damage <- r
		}
		timer := time.NewTimer(wait)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return
		}
	}
}

func startPoller(ctx context.Context, client *restClient, interval time.Duration) *poller {
	ctx, stop := context.WithCancel(ctx)
	p := &poller{latest: make(chan report, 1), damage: make(chan damageReport, 1), stop: stop, done: make(chan struct{})}
	// Cliente propio: el búfer del cuerpo no se comparte entre las dos rutinas.
	damageClient := &restClient{client: client.client, base: client.base}
	damageDone := make(chan struct{})
	guard.Go("daños de LMU", func() {
		defer close(damageDone)
		p.pollDamage(ctx, damageClient)
	})
	// Si cae, el REST caduca por edad y la SHM sigue dando fotos.
	guard.Go("REST de LMU", func() {
		defer func() {
			stop() // también si esta rutina ha caído
			<-damageDone
			client.client.CloseIdleConnections()
			close(p.done)
		}()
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
	// Las marcas pasan al reloj del núcleo desde el mismo instante.
	received := time.Now()
	started := func(at time.Time) time.Duration { return max(0, now-received.Sub(at)) }
	updated := false
	select {
	case r := <-p.latest:
		if r.standings != nil {
			c.standings, c.standingsAt = r.standings, started(r.standingsStarted)
		}
		if r.session != nil {
			c.session, c.sessionAt = r.session, started(r.sessionStarted)
		}
		updated = r.standings != nil || r.session != nil
	default:
	}
	select {
	case r := <-p.damage:
		// Un fallo borra lo anterior en el acto: no se arrastra.
		updated = updated || r.value.ok() || c.damage.ok()
		c.damage, c.damageAt = r.value, started(r.started)
	default:
	}
	return updated
}

func (p *poller) close() { p.stop(); <-p.done }
