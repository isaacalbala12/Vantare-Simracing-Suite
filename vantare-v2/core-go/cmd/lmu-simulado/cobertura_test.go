package main

import (
	"maps"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"vantare/core/internal/core"
	"vantare/core/internal/domain"
	"vantare/core/internal/lmu"
)

// cobertura apunta, por campo del modelo, las calidades con las que se ha visto.
type cobertura map[string]map[domain.QualityLevel]bool

func (c cobertura) mirar(v reflect.Value, ruta string) {
	switch v.Kind() {
	case reflect.Pointer:
		if !v.IsNil() {
			c.mirar(v.Elem(), ruta)
		}
	case reflect.Slice, reflect.Array:
		for i := range v.Len() {
			c.mirar(v.Index(i), ruta)
		}
	case reflect.Struct:
		if nivel := v.FieldByName("Level"); nivel.IsValid() && strings.HasPrefix(v.Type().Name(), "Quality[") {
			if c[ruta] == nil {
				c[ruta] = map[domain.QualityLevel]bool{}
			}
			c[ruta][nivel.Interface().(domain.QualityLevel)] = true
			return
		}
		for i := range v.NumField() {
			c.mirar(v.Field(i), ruta+"."+v.Type().Field(i).Name)
		}
	}
}

func (c cobertura) nunca() []string {
	var faltan []string
	for _, ruta := range slices.Sorted(maps.Keys(c)) {
		if !c[ruta][domain.QualityReliable] && !c[ruta][domain.QualityEstimated] {
			faltan = append(faltan, strings.TrimPrefix(ruta, "."))
		}
	}
	return faltan
}

// nadieLosDa son los campos que LMU no da o que todavía no se leen. Si uno
// empieza a llegar, se quita de aquí; uno nuevo no se añade sin decir por qué.
var nadieLosDa = []string{
	"Cars.DriverRating", "Cars.SafetyRating",
	"Player.Damage.Aero", "Player.Damage.RepairS", "Player.Damage.Suspension", "Player.Damage.SuspensionWheels", // de la REST de daños, que la repetición no lleva
	"Player.PitLossS", "Player.PitService.RefuelTargetL", "Player.PitService.RemainingS", "Player.PitService.Tyres",
	"Player.Strategy", // la calcula el núcleo solo si alguien la pide
	"Session.State", "Session.Timing.NextKind", "Session.Timing.NextStartsAtS", "Session.Timing.StartedAtS",
	"Session.Weather.PressurePa", "Session.Weather.WindDirectionRad",
}

// Todo lo demás se ve con valor en alguna sesión simulada, y el final sale una
// sola vez, con el reloj de la imagen que lo dice.
func TestLoQueLlegaDeVerdad(t *testing.T) {
	t.Parallel()
	p, err := plantilla47()
	if err != nil {
		t.Fatal(err)
	}
	visto := cobertura{}
	for _, caso := range []struct {
		nombre   string
		numero   int32
		segundos float64
		vueltas  int
	}{{"práctica", 1, 500, 0}, {"clasificación", 5, 300, 0}, {"carrera por tiempo", 10, 700, 0}, {"carrera por vueltas", 10, 0, 10}} {
		r := nuevaCarrera(p, 7, caso.numero)
		r.soloED = true
		yo := &r.coches[r.jugador]
		yo.combustible = yo.gasto * p.pista.largo * 1.5 // para que pare
		yo.golpes = [8]byte{1, 2}
		r.acabaEn(caso.segundos, caso.vueltas)
		n := core.New(1)
		// Un solo lector, que recuerda la sesión: lee cada evento al llegar a él.
		eventos, k := make([]lmu.ReplayEvent, 2*20*60*5), 0
		lector := lmu.NewReplay("1.4.2.0", eventos)
		var foto domain.Photo
		var finales []float64
		acabo := 0.0
		for paso := range 20 * 60 * 60 {
			r.avanzar()
			if r.pasos%pasosPorScoring != 0 {
				continue
			}
			// En carrera acaba el líder; si no, el piloto: en meta o en boxes.
			if r.fase == 8 && acabo == 0 && (caso.numero >= 10 || yo.meta || yo.estado >= entrando) {
				acabo = r.reloj
			}
			if acabo > 0 && r.reloj > acabo+60 {
				break
			}
			at := time.Duration(paso) * time.Second / 60
			copy(eventos[k:], []lmu.ReplayEvent{
				{Kind: lmu.ReplayEventRest, At: at, StandingsStarted: at, SessionStarted: at, Standings: r.parrilla, Session: r.sesionREST},
				{Kind: lmu.ReplayEventShm, At: at, Frame: r.imagen}})
			k += 2
			for range 2 {
				if err := n.Step(lector, at); err != nil {
					t.Fatal(err)
				}
			}
			n.Latest(&foto)
			visto.mirar(reflect.ValueOf(foto.Snapshot.State), "")
			if v, ok := foto.State.Session.Timing.FinishedAtS.Current(); ok && (len(finales) == 0 || finales[len(finales)-1] != v) {
				finales = append(finales, v)
			}
		}
		if acabo == 0 || len(finales) != 1 || math.Abs(finales[0]-acabo) > 1e-6 {
			t.Errorf("%s: finales %v, acabó en %v", caso.nombre, finales, acabo)
		}
		n.Close()
	}
	if faltan := visto.nunca(); !slices.Equal(faltan, nadieLosDa) {
		t.Errorf("nunca llegan:\n%v\nse esperaba:\n%v", faltan, nadieLosDa)
	}
}
