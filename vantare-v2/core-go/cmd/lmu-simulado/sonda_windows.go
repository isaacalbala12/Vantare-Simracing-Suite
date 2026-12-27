package main

// sonda: cliente de uno o dos núcleos a la vez. Mide el retraso desde que el
// simulador escribe un instante hasta que llega su foto y compara foto a foto lo
// que publican los dos cuando leyeron la misma imagen.

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"maps"
	"math"
	"os"
	"slices"
	"strings"
	"time"

	"vantare/core/internal/domain"
	"vantare/core/internal/ipc"
)

type recibida struct {
	en   time.Duration
	foto *domain.Snapshot
}

func sonda(argv []string) error {
	f := flag.NewFlagSet("sonda", flag.ContinueOnError)
	tuberias := f.String("pipes", "", "uno o dos nombres de tubería separados por coma (Rust primero)")
	archivoMarcas := f.String("marcas", "", "marcas escritas por el simulador")
	duracion := f.Duration("duracion", time.Minute, "cuánto escuchar")
	estrategia := f.Bool("estrategia", false, "pide también el consejo de estrategia, que el núcleo solo calcula si se pide")
	if err := f.Parse(argv); err != nil {
		return err
	}
	nombres := strings.Split(*tuberias, ",")
	if *tuberias == "" || len(nombres) > 2 {
		return errors.New("-pipes necesita uno o dos nombres")
	}
	demanda := ipc.All()
	if !*estrategia {
		demanda = ipc.DemandFromMask(demanda.Mask() &^ (1 << ipc.LiveStrategy))
	}
	fotos := make([][]recibida, len(nombres))
	acabado := make(chan error, len(nombres))
	limite := time.After(*duracion)
	fin := make(chan struct{})
	for i, nombre := range nombres {
		s, err := ipc.ConnectRequested(nombre, demanda, func(*ipc.Peer) bool { return true })
		if err != nil {
			return err
		}
		go func() {
			for {
				select {
				case p := <-s.Photos():
					fotos[i] = append(fotos[i], recibida{ahora(), p.Snapshot})
				case <-fin:
					acabado <- s.Close()
					return
				}
			}
		}()
	}
	<-limite
	close(fin)
	for range nombres {
		if err := <-acabado; err != nil {
			return err
		}
	}
	for i, nombre := range nombres {
		estados := map[domain.SourceState]int{}
		for _, r := range fotos[i] {
			estados[r.foto.State.SourceState]++
		}
		fmt.Printf("%s: %d fotos, por estado (0 espera,1 vivo,2 pausa,3 caducado,4 perdido) %v\n", nombre, len(fotos[i]), estados)
		transiciones(fotos[i], fotos[0])
	}
	if *archivoMarcas != "" {
		marcas, err := leerMarcas(*archivoMarcas)
		if err != nil {
			return err
		}
		for i, nombre := range nombres {
			retrasos(nombre, fotos[i], marcas)
		}
	}
	if len(nombres) == 2 {
		return comparar(fotos[0], fotos[1])
	}
	return nil
}

// transiciones lista cada cambio de estado, clase de sesión o parrilla, con los
// segundos desde la primera foto del primer núcleo.
func transiciones(fotos, origen []recibida) {
	antes := ""
	for _, r := range fotos {
		s := r.foto.State
		ahora := fmt.Sprintf("estado %d, sesión %d, %d coches, jugador %v, con dorsales %v", s.SourceState, s.Session.Kind.Value.Tag, len(s.Cars), s.Player != nil,
			len(s.Cars) > 0 && s.Cars[0].Number != "")
		if ahora != antes {
			antes = ahora
			fmt.Printf("  +%.2f s: %s\n", (r.en - origen[0].en).Seconds(), ahora)
		}
	}
}

func instante(s float64) int64 { return int64(math.Round(s * 1e6)) }

func leerMarcas(archivo string) (map[int64][]time.Duration, error) {
	f, err := os.Open(archivo)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	marcas := map[int64][]time.Duration{}
	lineas := bufio.NewScanner(f)
	for lineas.Scan() {
		var reloj float64
		var ns int64
		if _, err := fmt.Sscan(lineas.Text(), &reloj, &ns); err == nil {
			marcas[instante(reloj)] = append(marcas[instante(reloj)], time.Duration(ns))
		}
	}
	return marcas, lineas.Err()
}

// retrasos usa la primera foto de cada instante de la clasificación.
func retrasos(nombre string, fotos []recibida, marcas map[int64][]time.Duration) {
	var ms []float64
	visto := int64(-1)
	for _, r := range fotos {
		e := r.foto.State.Session.ElapsedS
		if e.Level != domain.QualityReliable || instante(e.Value) == visto {
			continue
		}
		visto = instante(e.Value)
		mejor := time.Duration(-1)
		for _, m := range marcas[visto] {
			// El mismo instante puede repetirse tras un reinicio: vale la escritura anterior más cercana.
			if d := r.en - m; d >= 0 && (mejor < 0 || d < mejor) {
				mejor = d
			}
		}
		if mejor >= 0 && mejor < time.Second {
			ms = append(ms, float64(mejor)/1e6)
		}
	}
	if len(ms) < 2 {
		fmt.Printf("%s: sin muestras de retraso\n", nombre)
		return
	}
	ms = ms[1:] // la primera es la foto que ya había al conectar
	slices.Sort(ms)
	fmt.Printf("%s: retraso mediana %.1f ms, p99 %.1f ms, máximo %.1f ms (%d muestras)\n",
		nombre, ms[len(ms)/2], ms[len(ms)*99/100], ms[len(ms)-1], len(ms))
}

// clave identifica la imagen que leyó el núcleo: el reloj de la clasificación
// (5 Hz) y los mandos del jugador (cambian en cada escritura).
func clave(s *domain.Snapshot) string {
	p := s.State.Player
	k := fmt.Sprintf("%d %d %.9f %d", s.State.SourceState, s.State.Session.Kind.Value.Tag, s.State.Session.ElapsedS.Value, len(s.State.Cars))
	if p != nil {
		k += fmt.Sprintf(" %v %v %v %v", p.Telemetry.SpeedMps.Value, p.Telemetry.Steering.Value, p.Telemetry.EngineSpeedRadS.Value, p.Fuel.LevelL.Value)
	}
	return k
}

func plano(s *domain.Snapshot) (map[string]string, error) {
	estado := s.State
	estado.Session.ID = 0 // cada núcleo numera las sesiones desde que arrancó
	bytes, err := json.Marshal(struct {
		State         domain.State
		SourceTime    time.Duration
		HasSourceTime bool
	}{estado, s.Origin.SourceTime, s.Origin.HasSourceTime})
	if err != nil {
		return nil, err
	}
	var v any
	if err := json.Unmarshal(bytes, &v); err != nil {
		return nil, err
	}
	campos := map[string]string{}
	aplanar(campos, "", v)
	return campos, nil
}

func aplanar(campos map[string]string, ruta string, v any) {
	switch v := v.(type) {
	case map[string]any:
		for k, hijo := range v {
			aplanar(campos, ruta+"."+k, hijo)
		}
	case []any:
		for i, hijo := range v {
			aplanar(campos, fmt.Sprintf("%s[%d]", ruta, i), hijo)
		}
		campos[ruta+".len"] = fmt.Sprint(len(v))
	default:
		campos[ruta] = fmt.Sprint(v)
	}
}

func sinIndices(ruta string) string {
	var b strings.Builder
	dentro := false
	for _, r := range ruta {
		switch {
		case r == '[':
			dentro = true
			b.WriteString("[*")
		case r == ']':
			dentro = false
			b.WriteRune(r)
		case !dentro:
			b.WriteRune(r)
		}
	}
	return b.String()
}

type diferencia struct {
	veces, seguidas int
	ejemplo         string
}

// comparar empareja por clave. Una diferencia que dura más de un segundo en el
// mismo campo se cuenta como persistente; las breves suelen ser que cada núcleo
// pidió el REST en otro momento.
func comparar(rust, goes []recibida) error {
	porClave := map[string]recibida{}
	for _, r := range rust {
		porClave[clave(r.foto)] = r
	}
	campos := map[string]*diferencia{}
	racha, desde := map[string]time.Duration{}, map[string]bool{}
	parejas, iguales := 0, 0
	for _, g := range goes {
		r, ok := porClave[clave(g.foto)]
		if !ok {
			continue
		}
		parejas++
		a, err := plano(r.foto)
		if err != nil {
			return err
		}
		b, err := plano(g.foto)
		if err != nil {
			return err
		}
		distintas := map[string]bool{}
		todas := maps.Clone(a)
		maps.Copy(todas, b)
		for ruta := range todas {
			if a[ruta] == b[ruta] {
				continue
			}
			distintas[ruta] = true
			d := campos[sinIndices(ruta)]
			if d == nil {
				d = &diferencia{ejemplo: fmt.Sprintf("%s en t=%.1f: Rust %q, Go %q", ruta, g.foto.State.Session.ElapsedS.Value, a[ruta], b[ruta])}
				campos[sinIndices(ruta)] = d
			}
			d.veces++
			if inicio, ok := racha[ruta]; !ok {
				racha[ruta] = g.en
			} else if g.en-inicio > time.Second && !desde[ruta] {
				desde[ruta] = true
				d.seguidas++
				d.ejemplo = fmt.Sprintf("%s durante >1 s en t=%.1f: Rust %q, Go %q", ruta, g.foto.State.Session.ElapsedS.Value, a[ruta], b[ruta])
			}
		}
		for ruta := range racha {
			if !distintas[ruta] {
				delete(racha, ruta)
				delete(desde, ruta)
			}
		}
		if len(distintas) == 0 {
			iguales++
		}
	}
	fmt.Printf("parejas de la misma imagen: %d (idénticas %d)\n", parejas, iguales)
	for _, ruta := range slices.Sorted(maps.Keys(campos)) {
		d := campos[ruta]
		fmt.Printf("  %s: %d parejas, %d persistentes; %s\n", ruta, d.veces, d.seguidas, d.ejemplo)
	}
	if parejas == 0 {
		return errors.New("ninguna foto emparejada")
	}
	return nil
}
