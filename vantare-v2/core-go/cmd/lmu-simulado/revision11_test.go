package main

// Revisión 11: la tabla de errores de lo que ve el piloto, por campo y por fase
// de carrera, con defectos al azar. VANTARE_SEMILLAS=n y VANTARE_SEMILLA=x como
// en TestAzar; VANTARE_TABLA=1 enseña la tabla entera.

import (
	"fmt"
	"math"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"vantare/core/internal/core"
	"vantare/core/internal/domain"
	"vantare/core/internal/lmu"
)

// r11Dist es un histograma de errores con cubos del 5 %.
type r11Dist struct {
	n, huecos, tipo int // tipo: segundos por vueltas o al revés
	sobre           int // por encima del límite
	cubos           map[int]int
	max             float64
	donde           string
	rachaMax        float64
	dondeRacha      string
	conFallo        map[uint64]bool
}

func (d *r11Dist) mete(v float64, limite float64, donde func() string, semilla uint64) {
	d.n++
	d.cubos[int(math.Floor(math.Log(max(v, 1e-3))/math.Log(1.05)))]++
	if v > d.max {
		d.max, d.donde = v, donde()
	}
	if v > limite {
		d.sobre++
		d.conFallo[semilla] = true
	}
}

func (d *r11Dist) cuantil(q float64) float64 {
	var claves []int
	total := 0
	for k, n := range d.cubos {
		claves, total = append(claves, k), total+n
	}
	sort.Ints(claves)
	acumulado := 0
	for _, k := range claves {
		if acumulado += d.cubos[k]; float64(acumulado) >= q*float64(total) {
			return min(d.max, math.Pow(1.05, float64(k+1)))
		}
	}
	return 0
}

type r11Tablas struct {
	mu sync.Mutex
	d  map[string]*r11Dist
}

func (t *r11Tablas) de(campo, fase string) *r11Dist {
	k := campo + " | " + fase
	d := t.d[k]
	if d == nil {
		d = &r11Dist{cubos: map[int]int{}, conFallo: map[uint64]bool{}}
		t.d[k] = d
	}
	return d
}

func (t *r11Tablas) suma(o *r11Tablas) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for k, x := range o.d {
		campo, fase, _ := strings.Cut(k, " | ")
		d := t.de(campo, fase)
		d.n, d.huecos, d.tipo, d.sobre = d.n+x.n, d.huecos+x.huecos, d.tipo+x.tipo, d.sobre+x.sobre
		for c, n := range x.cubos {
			d.cubos[c] += n
		}
		for s := range x.conFallo {
			d.conFallo[s] = true
		}
		if x.max > d.max {
			d.max, d.donde = x.max, x.donde
		}
		if x.rachaMax > d.rachaMax {
			d.rachaMax, d.dondeRacha = x.rachaMax, x.dondeRacha
		}
	}
}

func (t *r11Tablas) String() string {
	var claves []string
	for k := range t.d {
		claves = append(claves, k)
	}
	sort.Strings(claves)
	var b strings.Builder
	fmt.Fprintf(&b, "\n%-34s %9s %6s %6s %7s %7s %8s %7s %5s %6s", "campo | fase", "fotos", "hueco%", "tipo%", "p50", "p95", "max", "mal%", "sem.", "racha")
	for _, k := range claves {
		d := t.d[k]
		if os.Getenv("VANTARE_TABLA") == "mal" && d.sobre+d.tipo+d.huecos == 0 {
			continue
		}
		todo := float64(max(1, d.n+d.huecos+d.tipo))
		fmt.Fprintf(&b, "\n%-34s %9d %6.2f %6.2f %7.3f %7.3f %8.2f %7.3f %5d %5.1fs  [%s] {%s}", k, d.n+d.huecos+d.tipo, 100*float64(d.huecos)/todo, 100*float64(d.tipo)/todo,
			d.cuantil(0.5), d.cuantil(0.95), d.max, 100*float64(d.sobre+d.tipo)/todo, len(d.conFallo), d.rachaMax, d.donde, d.dondeRacha)
	}
	return b.String()
}

type r11Previo struct {
	con        int
	at         float64
	tipo       byte // 'h', 's', 'v'
	valor      float64
	verdad     float64
	cambio     float64 // cuándo cambió de tipo
	antes      byte    // tipo anterior al cambio
	malDesde   float64
	mal, visto bool
}

type r11Ojo struct {
	r            *r11
	t            *r11Tablas
	previo       map[string]*r11Previo
	lider        map[string]int     // referencia que se enseñaba
	desdeL       map[string]float64 // desde cuándo
	corte        float64            // fin del último corte
	corteLargo   float64            // ídem, de los que borran la historia (maxGapS)
	sc           float64            // última vez con coche de seguridad
	cortes       int
	cruces       []float64
	estaba, esta []bool
	ultima       float64
}

// mira anota un valor. verdadTipo 0 si no hay verdad con que comparar el tipo.
func (o *r11Ojo) mira(campo, fase string, quien *r11Coche, con int, tipo byte, v float64, verdadTipo byte, verdad, limite float64) {
	d := o.t.de(campo, fase)
	t := o.r.t
	nota := func() string {
		return fmt.Sprintf("%d t=%.1f %s con %d: %c%.2f, verdad %c%.2f", o.r.semilla, t, quien.nombre, con, tipo, v, verdadTipo, verdad)
	}
	mal := false
	switch {
	case tipo == 'h':
		if verdadTipo == 'h' {
			d.n++ // hueco cuando toca
		} else {
			d.huecos++
		}
	case verdadTipo != tipo && verdadTipo != 0:
		d.tipo++
		d.conFallo[o.r.semilla] = true
		mal = true
		if d.donde == "" {
			d.donde = nota()
		}
	default:
		e := math.Abs(v - verdad)
		d.mete(e, limite, nota, o.r.semilla)
		mal = e > limite
	}
	k := campo + quien.nombre
	p := o.previo[k]
	if p == nil {
		p = &r11Previo{}
		o.previo[k] = p
	}
	if !p.visto || p.con != con || t-p.at > 0.35 {
		*p = r11Previo{con: con, tipo: tipo, visto: true, cambio: -1e9}
	} else {
		if tipo == p.tipo && tipo == 's' {
			// El salto entre fotos seguidas que la verdad no explica.
			salto := math.Abs((v - p.valor) - (verdad - p.verdad))
			o.t.de("salto "+campo, fase).mete(salto, 1, func() string {
				return fmt.Sprintf("%d t=%.1f %s con %d: %.2f→%.2f, verdad %.2f→%.2f", o.r.semilla, t, quien.nombre, con, p.valor, v, p.verdad, verdad)
			}, o.r.semilla)
		}
		if tipo != p.tipo {
			if tipo == p.antes && t-p.cambio < 5 {
				vaiven := string([]byte{p.antes, p.tipo, tipo})
				o.t.de("vaivén "+campo+" "+vaiven, fase).mete(t-p.cambio, 0, nota, o.r.semilla)
			}
			p.antes, p.cambio = p.tipo, t
		}
	}
	if mal {
		if !p.mal {
			p.malDesde = t - 0.2
		}
		if racha := t - p.malDesde; racha > d.rachaMax {
			d.rachaMax, d.dondeRacha = racha, nota()
		}
	}
	p.mal = mal
	p.at, p.tipo, p.valor, p.verdad = t, tipo, v, verdad
}

func (o *r11Ojo) fase(c, l *r11Coche, desdeL float64) string {
	r := o.r
	vuelta := 1.1 * r.largo / r.v0 / min(c.ritmo, l.ritmo)
	switch t := r.t; {
	case r.fase < 5:
		return "0 formación"
	case t-max(c.enGaraje, l.enGaraje) < 3*vuelta:
		return "9 garaje"
	case c.enBoxes && l.enBoxes:
		return "3b los dos en boxes"
	case c.enBoxes || l.enBoxes:
		return "3 en boxes"
	case t-o.corteLargo < vuelta:
		return "4c corte de 10 s"
	case t-o.corte < 10:
		return "4 corte <10 s"
	case t-max(c.tocadoVuelta, l.tocadoVuelta) < vuelta:
		return "6 vuelve/trompo"
	case t-max(c.tocadoBoxes, l.tocadoBoxes) < vuelta && r.verde > 0 && max(c.tocadoBoxes, l.tocadoBoxes) > 0:
		return "5 tras boxes"
	case t-o.corte < vuelta:
		return "4b corte <1 v"
	case r.abre > r.verde && t-r.abre < vuelta:
		return "1 recién abierto"
	case c.foto < r.largo:
		return "2 primera vuelta"
	case t-desdeL < 10:
		return "7 cambio líder"
	}
	return "8 limpio"
}

func r11Correr(t *testing.T, r *r11, tablas *r11Tablas) *r11 {
	t.Helper()
	mio := &r11Tablas{d: map[string]*r11Dist{}}
	o := &r11Ojo{r: r, t: mio, previo: map[string]*r11Previo{}, lider: map[string]int{}, desdeL: map[string]float64{}, corte: -1e9, corteLargo: -1e9, sc: -1e9,
		cruces: make([]float64, len(r.coches)), estaba: make([]bool, len(r.coches)), esta: make([]bool, len(r.coches))}
	c := core.New(1)
	defer c.Close()
	acaba := r.abre + r.dura
	eventos := make([]lmu.ReplayEvent, int(r.dura/r11Paso)+10)
	lector := lmu.NewReplay("1.4.2.0", eventos)
	k := 0
	var foto domain.Photo
	tanda := r11Tanda{}
	for r.t < acaba {
		r.paso()
		clasificacion := r.pasos%r11Scoring == 0
		if clasificacion || r.rapidas {
			r.escribir(clasificacion)
		}
		tanda.sigue(r)
		if r.t < r.abre || !clasificacion && !r.rapidas {
			continue
		}
		at := time.Duration(math.Round(r.t*1000)) * time.Millisecond
		if o.cortes < len(r.cortes) && r.t >= r.cortes[o.cortes][0] {
			if r.t < r.cortes[o.cortes][1] {
				c.Tick(at)
				o.corte = r.t
				if r.cortes[o.cortes][1]-r.cortes[o.cortes][0] > 9.6 {
					o.corteLargo = r.t
				}
				continue
			}
			o.cortes++
		}
		eventos[k] = lmu.ReplayEvent{Kind: lmu.ReplayEventShm, At: at, Frame: r.b}
		k++
		if err := c.Step(lector, at); err != nil {
			t.Fatalf("%v t=%.1f: %v", r, r.t, err)
		}
		if !clasificacion {
			continue
		}
		c.Latest(&foto)
		o.ver(t, &foto.State, &tanda)
		r11Rastro(t, r, &foto.State)
	}
	tablas.suma(mio)
	if os.Getenv("VANTARE_RASTRO") != "" {
		t.Logf("%v, verde a %.0f, contador %.2f, cortes %.1f, coche de seguridad %.0f", r, r.verde, r.coches[r.jugador].contador, r.cortes, r.sc)
	}
	return r
}

// r11Tanda es la verdad de la tanda del jugador.
type r11Tanda struct {
	desde  float64
	vuelta int
	sabe   bool
	salio  float64
	cruce  float64
}

func (x *r11Tanda) sigue(r *r11) {
	yo := &r.coches[r.jugador]
	if !x.sabe && r.verde > 0 && !yo.enBoxes {
		x.sabe, x.desde, x.vuelta = true, r.verde, 0
	}
	if yo.salioBoxes != x.salio {
		x.sabe, x.salio, x.desde, x.vuelta = true, yo.salioBoxes, yo.salioBoxes, yo.vueltaSalio
	}
}

func r11Gap(q domain.Quality[domain.Gap]) (byte, float64) {
	g, ok := q.Current()
	switch {
	case !ok:
		return 'h', 0
	case g.Kind == domain.GapKindTime:
		return 's', g.Seconds
	}
	return 'v', float64(g.Count)
}

func (o *r11Ojo) ver(t *testing.T, s *domain.State, tanda *r11Tanda) {
	r := o.r
	largo := r.largo
	if len(s.Cars) != len(r.presentes) || s.Player == nil {
		t.Fatalf("%v t=%.1f: %d coches de %d", r, r.t, len(s.Cars), len(r.presentes))
	}
	yo := &r.coches[r.jugador]
	porPos := map[uint32]int{}
	type clave struct {
		clase string
		p     uint32
	}
	porClase := map[clave]int{}
	for k := range s.Cars {
		i := r.presentes[k]
		if p, ok := s.Cars[k].Position.Current(); ok {
			porPos[p] = i
		}
		if p, ok := s.Cars[k].ClassPosition.Current(); ok {
			porClase[clave{r.coches[i].clase, p}] = i
		}
	}
	for k := range s.Cars {
		car, i := &s.Cars[k], r.presentes[k]
		c := &r.coches[i]
		p, _ := car.Position.Current()
		pc, _ := car.ClassPosition.Current()
		for _, x := range [...]struct {
			campo string
			q     domain.Quality[domain.Gap]
			con   func() (int, bool)
		}{
			{"clase líder", car.GapClassLeader, func() (int, bool) { i, ok := porClase[clave{c.clase, 1}]; return i, ok && pc > 1 }},
			{"clase delante", car.GapClassAhead, func() (int, bool) { i, ok := porClase[clave{c.clase, pc - 1}]; return i, ok && pc > 1 }},
			{"general líder", car.GapLeader, func() (int, bool) { i, ok := porPos[1]; return i, ok && p > 1 }},
			{"general delante", car.GapAhead, func() (int, bool) { i, ok := porPos[p-1]; return i, ok && p > 1 }},
		} {
			con, ok := x.con()
			if !ok {
				continue
			}
			if len(x.campo) > 7 && x.campo[:7] == "general" && r.nativo == 1 {
				continue // lo da LMU
			}
			l := &r.coches[con]
			kl := x.campo + c.nombre
			if antes, ok := o.lider[kl]; !ok || antes != con {
				o.lider[kl], o.desdeL[kl] = con, r.t
				if !ok {
					o.desdeL[kl] = -1e9
				}
			}
			tipo, v := r11Gap(x.q)
			fase := o.fase(c, l, o.desdeL[kl])
			separa := (l.foto - c.foto) / largo
			if c.desdeBoxes || l.desdeBoxes {
				continue // aún no ha salido: no hay diferencia que valga
			}
			if separa < 0 { // posiciones tarde: el de delante ya es el de detrás
				o.mira(x.campo, fase, c, con, tipo, v, 's', 0, 1)
				continue
			}
			paso, hay := l.pasoPor(c.foto)
			if hay && r.fase >= 5 && paso < r.verde {
				continue // el de delante pasó aún en formación o parado en la parrilla
			}
			verdadTipo, verdad := byte('s'), r.t-paso
			if separa >= 1 {
				verdadTipo, verdad = 'v', math.Floor(separa)
				if x := separa - verdad; tipo == 'v' && (x < 0.002 && v == verdad-1 || x > 0.998 && v == verdad+1) {
					verdad = v
				}
			}
			if math.Abs(separa-1) < 0.002 {
				verdadTipo = tipo
				if tipo == 's' {
					verdad = v
				}
			}
			if verdadTipo == 's' && !hay {
				// En la parrilla nadie ha pasado por ahí: solo importa que no diga
				// vueltas. Se cuenta aparte.
				if tipo == 'v' {
					o.mira(x.campo, fase, c, con, tipo, v, 's', 0, 1)
				} else {
					delete(o.previo, x.campo+c.nombre)
				}
				continue
			}
			o.mira(x.campo, fase, c, con, tipo, v, verdadTipo, verdad, 1)
		}
		if i != r.jugador {
			metros := math.Remainder(c.foto-yo.foto, largo)
			g, ok := car.RelativeS.Current()
			if ok && math.Abs(metros) > largo/4 && math.Signbit(metros) != math.Signbit(g) {
				metros -= math.Copysign(largo, metros)
			}
			fase := o.fase(c, yo, -1e9)
			if v, ok := car.RelativeLaps.Current(); !ok {
				o.mira("relativo vueltas", fase, c, r.jugador, 'h', 0, 's', 0, 0.5)
			} else if ok && math.Abs(math.Abs(metros)-largo/2) > largo/20 && !c.desdeBoxes && !yo.desdeBoxes {
				quiero := math.Round((c.foto - yo.foto - metros) / largo)
				o.mira("relativo vueltas", fase, c, r.jugador, 's', float64(v), 's', quiero, 0.5)
			}
			if r.fase == 6 {
				o.sc = r.t
			}
			if !c.enBoxes && !yo.enBoxes && math.Abs(metros) < 1500 && math.Abs(metros) < 0.35*largo {
				// Cuánto hace que el de delante de los dos pasó por donde va el otro.
				detras, delante, signo := c, yo, -1.0
				if metros > 0 {
					detras, delante, signo = yo, c, 1
				}
				vueltas := math.Round((delante.foto - detras.foto - math.Abs(metros)) / largo)
				paso, hay := delante.pasoPor(detras.foto + vueltas*largo)
				tipo := byte('s')
				if !ok {
					tipo = 'h'
				}
				if r.t-o.sc < 60 {
					fase = "SC"
				}
				if hay && paso >= r.verde {
					o.mira("relativo segundos", fase, c, r.jugador, tipo, g, 's', signo*(r.t-paso), 2)
				}
			} else {
				delete(o.previo, "relativo segundos"+c.nombre)
			}
		}
		if c.cruce != o.cruces[i] {
			o.cruces[i], c.cruceEnCorte = c.cruce, r.t-o.ultima > 0.25 || !o.estaba[i]
		}
		o.esta[i] = true
		if !r.conInicio {
			v, ok := car.LapElapsedS.Current()
			tipo := byte('s')
			if !ok {
				tipo = 'h'
			}
			verdadTipo := byte('s')
			if !c.hayCruce || c.cruce < r.abre || c.desdeBoxes {
				verdadTipo = 'h' // no lo ha podido ver
			}
			campo := "cronómetro rivales"
			if i == r.jugador {
				campo = "cronómetro jugador"
			}
			fase := "fotos seguidas"
			if c.cruceEnCorte {
				fase = "meta en un corte"
			}
			if o.fase(c, c, -1e9) == "9 garaje" {
				fase = "garaje"
			}
			if verdadTipo == 's' || ok {
				o.mira(campo, fase, c, i, tipo, v, verdadTipo, r.t-c.cruce, 0.25)
			}
		}
	}
	o.ultima = r.t
	copy(o.estaba, o.esta)
	clear(o.esta)
	o.jugador(s, tanda)
}

func (o *r11Ojo) jugador(s *domain.State, tanda *r11Tanda) {
	r := o.r
	yo := &r.coches[r.jugador]
	f := &s.Player.Fuel
	fase := o.fase(yo, yo, -1e9)
	valor := func(q domain.Quality[float64]) (byte, float64) {
		if v, ok := q.Current(); ok {
			return 's', v
		}
		return 'h', 0
	}
	if yo.desdeBoxes {
		return
	}
	verdes := 0
	for range yo.verdes {
		verdes++
	}
	// El consumo en verde: error en tanto por ciento.
	if tipo, v := valor(f.PerLapL); verdes >= 2 && r.abre < r.verde || tipo == 's' {
		o.mira("L/vuelta (%)", fase, yo, r.jugador, tipo, 100*v/yo.porVuelta, 's', 100, 8)
		tipo, v = valor(f.LapsLeft)
		o.mira("vueltas que quedan (%)", fase, yo, r.jugador, tipo, 100*(v+1e-9)/(yo.litros/yo.porVuelta+1e-9), 's', 100, 8)
	}
	en := yo.foto/r.largo - math.Floor(yo.foto/r.largo)
	if r.fase == 5 && !yo.vueltaSucia && yo.foto > 0 {
		if tipo, v := valor(f.LapProjectionL); en > 0.25 || tipo == 's' {
			fase := "1 antes de media vuelta"
			if en > 0.5 {
				fase = "2 desde media vuelta"
			}
			if yo.cruceEnCorte || r.t-o.corte < r.t-yo.cruce {
				fase += " con corte"
			}
			o.mira("previsto de la vuelta (%)", fase, yo, r.jugador, tipo, 100*v/(yo.porVuelta*yo.factor), 's', 100, 15)
		}
	}
	if r.fase >= 5 && !yo.enBoxes && tanda.sabe {
		st := &s.Player.Stint
		sabe := tanda.desde > r.abre || yo.foto < r.largo && r.verde > 0 || o.previo["tanda vueltas"+yo.nombre] != nil
		if !sabe {
			return
		}
		cerca := min(en, 1-en)*r.largo < 3*r.v0 || r.t-yo.cruce < 2
		if v, ok := st.Laps.Current(); !cerca {
			tipo := byte('s')
			if !ok {
				tipo = 'h'
			}
			o.mira("tanda vueltas", fase, yo, r.jugador, tipo, float64(v), 's', float64(max(0, int(math.Floor(yo.foto/r.largo))-tanda.vuelta)), 0.5)
		}
		tipo, v := valor(st.ElapsedS)
		o.mira("tanda segundos", fase, yo, r.jugador, tipo, v, 's', r.t-tanda.desde, 3)
	}
}

func r11Semillas(n int) []uint64 {
	if one, err := strconv.ParseUint(os.Getenv("VANTARE_SEMILLA"), 10, 64); err == nil {
		return []uint64{one}
	}
	if x, err := strconv.Atoi(os.Getenv("VANTARE_SEMILLAS")); err == nil {
		n = x
	}
	desde, _ := strconv.Atoi(os.Getenv("VANTARE_DESDE"))
	var s []uint64
	for i := range n {
		s = append(s, uint64(desde+i+1))
	}
	return s
}

func r11Todas(t *testing.T, n int, a r11Ajustes) *r11Tablas {
	t.Helper()
	tablas := &r11Tablas{d: map[string]*r11Dist{}}
	t.Run("semillas", func(t *testing.T) {
		for _, s := range r11Semillas(n) {
			t.Run(fmt.Sprint(s), func(t *testing.T) {
				t.Parallel()
				r11Correr(t, r11Nueva(s, a), tablas)
			})
		}
	})
	if os.Getenv("VANTARE_TABLA") != "" {
		t.Log(tablas)
	}
	return tablas
}

// r11Admite es la parte de fotos-coche (en %) que puede pasar del límite de cada
// campo, por fase; lo que no está aquí solo se mide.
var r11Admite = map[string]float64{
	"clase líder | 7 cambio líder":                     0,
	"clase líder | 8 limpio":                           0,
	"clase líder | 4b corte <1 v":                      0,
	"clase delante | 7 cambio líder":                   0,
	"clase delante | 8 limpio":                         0,
	"clase delante | 4b corte <1 v":                    0,
	"clase delante | 2 primera vuelta":                 0,
	"clase delante | 3b los dos en boxes":              0,
	"general líder | 8 limpio":                         0,
	"general delante | 8 limpio":                       0,
	"general delante | 3b los dos en boxes":            0,
	"cronómetro jugador | fotos seguidas":              0,
	"cronómetro rivales | fotos seguidas":              0,
	"relativo vueltas | 1 recién abierto":              0,
	"relativo vueltas | 2 primera vuelta":              0,
	"relativo vueltas | 3 en boxes":                    0,
	"relativo vueltas | 4 corte <10 s":                 0,
	"relativo vueltas | 4b corte <1 v":                 0,
	"relativo vueltas | 5 tras boxes":                  0,
	"relativo vueltas | 6 vuelve/trompo":               0,
	"relativo vueltas | 8 limpio":                      0,
	"relativo vueltas | 9 garaje":                      0,
	"L/vuelta (%) | 8 limpio":                          0,
	"L/vuelta (%) | 5 tras boxes":                      0,
	"vueltas que quedan (%) | 8 limpio":                0,
	"vueltas que quedan (%) | 5 tras boxes":            0,
	"previsto de la vuelta (%) | 2 desde media vuelta": 0,
	"tanda vueltas | 8 limpio":                         0,
	"tanda segundos | 8 limpio":                        0,
	"tanda segundos | 1 recién abierto":                0,
}

func TestRevision11Tabla(t *testing.T) {
	t.Parallel()
	tablas := r11Todas(t, 8, r11Ajustes{})
	for k, admite := range r11Admite {
		d := tablas.d[k]
		if d == nil {
			continue
		}
		todo := float64(d.n + d.huecos + d.tipo)
		if malas := 100 * float64(d.sobre+d.tipo) / todo; malas > admite {
			var semillas []uint64
			for s := range d.conFallo {
				semillas = append(semillas, s)
			}
			slices.Sort(semillas)
			t.Errorf("%s: %.4f %% mal; el peor [%s]; el más largo %.1f s {%s}; semillas %v", k, malas, d.donde, d.rachaMax, d.dondeRacha, semillas)
		}
	}
}

// r11Rastro escribe unos coches entre dos instantes: VANTARE_RASTRO=1500-1510:2,9.
func r11Rastro(t *testing.T, r *r11, s *domain.State) {
	var a, b float64
	var lista string
	if n, _ := fmt.Sscanf(os.Getenv("VANTARE_RASTRO"), "%f-%f:%s", &a, &b, &lista); n != 3 || r.t < a || r.t > b {
		return
	}
	for _, x := range strings.Split(lista, ",") {
		i, _ := strconv.Atoi(x)
		for k := range s.Cars {
			if r.presentes[k] != i {
				continue
			}
			c, o := &s.Cars[k], &r.coches[i]
			t.Logf("t=%.1f tanda %+v f%d %s id%d P%d/%d s=%.1f (%.4f v) v=%.1f est %d boxes %v | vta %d dist %.1f crono %.2f (%.2f) últ %.2f | rel %+d %.1f | cl %+v %+v | gen %+v %+v",
				r.t, s.Player.Stint, r.fase, o.nombre, c.ID, c.Position.Value, c.ClassPosition.Value, o.foto, o.foto/r.largo, o.fotoV, o.estado, o.enBoxes,
				c.Laps.Value, c.LapDistanceM.Value, c.LapElapsedS.Value, r.t-o.cruce, c.LastLapS.Value, c.RelativeLaps.Value, c.RelativeS.Value,
				c.GapClassLeader, c.GapClassAhead, c.GapLeader, c.GapAhead)
		}
	}
}
