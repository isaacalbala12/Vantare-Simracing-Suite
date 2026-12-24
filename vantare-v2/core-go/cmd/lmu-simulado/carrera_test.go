package main

import (
	"bytes"
	"encoding/binary"
	"math"
	"os"
	"sync"
	"testing"
	"time"

	"vantare/core/internal/core"
	"vantare/core/internal/domain"
	"vantare/core/internal/lmu"
)

// plantilla47 se lee una vez para todas las pruebas, que no la cambian.
var plantilla47 = sync.OnceValues(func() (*plantilla, error) {
	return cargarPlantilla("../../../testdata/rust-port/lmu47-high-rate-60s.tar.gz")
})

// Veinte minutos de carrera pasan por el traductor real sin un solo rechazo y
// con lo que tiene que pasar: vueltas, adelantamientos, doblados y boxes.
func TestCarreraCreibleParaElNucleo(t *testing.T) {
	t.Parallel()
	p, err := plantilla47()
	if err != nil {
		t.Fatal(err)
	}
	r := nuevaCarrera(p, 7, 10)
	gemela := nuevaCarrera(p, 7, 10)
	gemela.soloED = true // y con la clasificación, la imagen es la misma
	for range 600 {
		r.avanzar()
		gemela.avanzar()
	}
	if !bytes.Equal(r.imagen, gemela.imagen) {
		t.Fatal("la misma semilla no repite la carrera")
	}
	var eventos []lmu.ReplayEvent
	replay := func() *domain.Photo {
		c := core.New(1)
		defer c.Close()
		lector := lmu.NewReplay("1.4.2.0", eventos)
		for _, e := range eventos {
			if err := c.Step(lector, e.At); err != nil {
				t.Fatal(err)
			}
		}
		foto := &domain.Photo{}
		c.Latest(foto)
		return foto
	}
	posicion := map[int32]int{}
	adelantamientos, doblados, enBoxes := 0, 0, 0
	for segundo := range 20 * 60 {
		for range 60 {
			r.avanzar()
		}
		vistas := map[int]bool{}
		for i := range r.coches {
			c := &r.coches[i]
			if vistas[c.posicion] {
				t.Fatalf("posición %d repetida", c.posicion)
			}
			vistas[c.posicion] = true
			if antes, ok := posicion[c.ranura]; ok && c.posicion < antes {
				adelantamientos++
			}
			posicion[c.ranura] = c.posicion
			if c.vueltasDetras > 0 {
				doblados++
			}
			if c.estado == parado {
				enBoxes++
			}
			if c.combustible <= 0 {
				t.Fatalf("t=%d: %s sin combustible", segundo, c.conductor)
			}
		}
		if segundo%60 == 59 {
			at := time.Duration(segundo) * time.Second
			eventos = []lmu.ReplayEvent{
				{Kind: lmu.ReplayEventRest, At: at, StandingsStarted: at, SessionStarted: at, Standings: r.parrilla, Session: r.sesionREST},
				{Kind: lmu.ReplayEventShm, At: at, Frame: bytes.Clone(r.imagen)},
			}
			s := replay().Snapshot.State
			if s.SourceState != domain.SourceStateLive || len(s.Cars) != 47 || s.Player == nil {
				t.Fatalf("t=%d: estado %v, %d coches, jugador %v", segundo, s.SourceState, len(s.Cars), s.Player)
			}
			for _, coche := range s.Cars {
				if coche.Number == "" || coche.Class == nil || coche.Pose.Level != domain.QualityReliable {
					t.Fatalf("t=%d: coche incompleto %+v", segundo, coche)
				}
			}
		}
	}
	if adelantamientos == 0 || doblados == 0 || enBoxes == 0 {
		t.Fatalf("adelantamientos %d, doblados %d, boxes %d", adelantamientos, doblados, enBoxes)
	}
	r.menu()
	eventos = []lmu.ReplayEvent{{Kind: lmu.ReplayEventShm, Frame: r.imagen}}
	if s := replay().Snapshot.State; s.SourceState != domain.SourceStateWaiting || len(s.Cars) != 0 {
		t.Fatalf("menú: estado %v, %d coches", s.SourceState, len(s.Cars))
	}
}

// Con un trazado de verdad los coches van por él, sin estirarlo, y la imagen lleva
// su nombre y su longitud.
func TestTrazadoDeVerdad(t *testing.T) {
	const archivo = "../../../native/compositor/src/widgets/track_map/pistas/silverstone-international-circuit.bin"
	comun, err := plantilla47()
	if err != nil {
		t.Fatal(err)
	}
	p := *comun
	if err := p.cambiarCircuito("Silverstone International Circuit", 2962.1, archivo); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(archivo)
	if err != nil {
		t.Fatal(err)
	}
	for i := range p.pista.x {
		cerca := math.Inf(1)
		for j := 0; j < len(b); j += 4 {
			x, z := int16(binary.LittleEndian.Uint16(b[j:])), int16(binary.LittleEndian.Uint16(b[j+2:]))
			cerca = min(cerca, math.Hypot(p.pista.x[i]-float64(x)/4, p.pista.z[i]-float64(z)/4))
		}
		if cerca > 6 {
			t.Fatalf("el metro %d está a %.1f m del trazado", i*10, cerca)
		}
	}
	r := nuevaCarrera(&p, 1, 10)
	for range 60 {
		r.avanzar()
	}
	if got := leerF64(r.imagen, 1720); got != 2962.1 {
		t.Errorf("longitud %v", got)
	}
}
