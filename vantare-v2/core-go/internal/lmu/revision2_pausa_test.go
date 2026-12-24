package lmu

import (
	"testing"

	"vantare/core/internal/core"
	"vantare/core/internal/domain"
)

// Segunda revisión del Relative nuevo (#3048): hecho del núcleo real que rompe
// su tabla. En pausa basta una respuesta REST de más de 500 ms (el cliente
// espera hasta 750 ms y tras un fallo se frena hasta 2 s) para publicar «datos
// antiguos» y, al volver, «pausa» otra vez con la última tabla buena dentro.
// El consumidor lo ve en native/compositor/tests/revision2_carrera.rs.
func TestRevision2UnBacheRESTEnPausaPublicaStaleYVuelveAPausa(t *testing.T) {
	opens := 0
	l := scripted(t, &scriptedSource{frame: real44(t)}, &opens)
	c := core.New(1)
	defer c.Close()
	rest := func(at int) {
		session(t, &l.t, `{"inRealtime":false,"gamePhase":5,"session":"PRACTICE1"}`, ms(at))
	}
	rest(0)
	live := step(t, c, l, 0)
	same(t, "en marcha", live.SourceState, domain.SourceStateLive)
	rest(490)
	same(t, "pausa", step(t, c, l, 500).SourceState, domain.SourceStatePaused)
	same(t, "aún en pausa", step(t, c, l, 900).SourceState, domain.SourceStatePaused)
	same(t, "bache", step(t, c, l, 1000).SourceState, domain.SourceStateStale)
	rest(1100)
	o := see(t, &l.t, real44(t), build13, ms(1100))
	if err := c.Observe(&o); err != nil {
		t.Fatal(err)
	}
	again := latestPhoto(c).State
	same(t, "vuelve la pausa", again.SourceState, domain.SourceStatePaused)
	same(t, "con todos los coches", len(again.Cars), len(live.Cars))
	same(t, "y su posición buena", again.Cars[0].Position, live.Cars[0].Position)
}
