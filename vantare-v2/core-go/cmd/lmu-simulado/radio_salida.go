package main

// lmu-simulado radio: escribe el audio entero de cada carrera con guion, su
// registro y la página para oírla. Los clips no van en el repositorio.

import (
	_ "embed"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"vantare/core/internal/engineer"
)

const (
	radioHz = 24000
	// paginaHz es a lo que viaja cada clip dentro de la página: la radio no pasa
	// de unos 6 kHz.
	paginaHz = 16000
	// sinVoz es lo que se le supone a una variante aún sin grabar, con radio.
	sinVoz = 2260 * time.Millisecond
)

type claveClip struct {
	aviso    engineer.Intent
	variante uint8
}

type clip struct {
	muestras []int16
	dura     time.Duration
}

func nombreClip(i engineer.Intent, variante uint8) string {
	return fmt.Sprintf("es/%s-%d.wav", i.Key(), variante)
}

// cargarClips lee la voz grabada, le pone la radio del producto y la lleva a la
// frecuencia de la mezcla. Las variantes que no estén quedan mudas.
// Devuelve también cuántos clips pertenecen a Intents+Extra para no alterar el
// registro de los guiones anteriores.
func cargarClips(dir string) (map[claveClip]clip, int, error) {
	clips := map[claveClip]clip{}
	base := slices.Concat(engineer.Intents, engineer.Extra)
	todos := append(slices.Clone(base), clipsFase2()...)
	grabadasBase := 0
	for idx, intent := range todos {
		for variante := uint8(1); variante <= engineer.Variants; variante++ {
			ruta := filepath.Join(dir, filepath.FromSlash(nombreClip(intent, variante)))
			b, err := os.ReadFile(ruta)
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				return nil, 0, err
			}
			// RadioWAV exige lo mismo que el producto: lo que aquí no entra,
			// tampoco sonaría en el juego.
			wav, dura, err := engineer.RadioWAV(b, radioEfecto)
			if err != nil {
				return nil, 0, fmt.Errorf("%s: %w", ruta, err)
			}
			le := binary.LittleEndian
			canales, hz := int(le.Uint16(wav[22:])), int(le.Uint32(wav[24:]))
			muestras := make([]int16, (len(wav)-44)/(2*canales))
			for i := range muestras {
				muestras[i] = int16(le.Uint16(wav[44+2*canales*i:]))
			}
			clips[claveClip{intent, variante}] = clip{remuestrear(muestras, hz, radioHz), dura}
			if idx < len(base) {
				grabadasBase++
			}
		}
	}
	return clips, grabadasBase, nil
}

func clipsFase2() []engineer.Intent {
	var out []engineer.Intent
	for i := engineer.BoxNowOrNext; i <= engineer.MissedEntryNotEnough; i++ {
		if i.Key() != "" {
			out = append(out, i)
		}
	}
	return out
}

// remuestrear basta en lineal: la radio ya ha quitado los agudos.
func remuestrear(x []int16, de, a int) []int16 {
	if de == a || len(x) < 2 {
		return x
	}
	y := make([]int16, len(x)*a/de)
	for i := range y {
		en := float64(i) * float64(de) / float64(a)
		j := min(int(en), len(x)-2)
		y[i] = int16(float64(x[j]) + (float64(x[j+1])-float64(x[j]))*min(1, en-float64(j)))
	}
	return y
}

// mezclar pone cada aviso en su sitio y lo corta donde se cortó.
func mezclar(dura float64, dichos []radioDicho, clips map[claveClip]clip) []int16 {
	pista := make([]int16, int(dura*radioHz))
	const caida = radioHz / 200 // 5 ms para que un corte no chasquee
	for _, d := range dichos {
		m := clips[claveClip{d.intent, d.Variante}].muestras
		if d.Cortado {
			m = m[:min(len(m), int((d.Acabo-d.Empezo)*radioHz/1000))]
		}
		desde := int(d.Empezo * radioHz / 1000)
		for i, v := range m {
			if quedan := len(m) - i; d.Cortado && quedan < caida {
				v = int16(int(v) * quedan / caida)
			}
			if desde+i < len(pista) {
				pista[desde+i] = v
			}
		}
	}
	return pista
}

func wavDe(formato, bits int, datos []byte) []byte {
	le := binary.LittleEndian
	ancho := bits / 8
	b := make([]byte, 44, 44+len(datos))
	copy(b, "RIFF")
	le.PutUint32(b[4:], uint32(36+len(datos)))
	copy(b[8:], "WAVEfmt ")
	le.PutUint32(b[16:], 16)
	le.PutUint16(b[20:], uint16(formato))
	le.PutUint16(b[22:], 1)
	le.PutUint32(b[24:], radioHz)
	le.PutUint32(b[28:], uint32(radioHz*ancho))
	le.PutUint16(b[32:], uint16(ancho))
	le.PutUint16(b[34:], uint16(bits))
	copy(b[36:], "data")
	le.PutUint32(b[40:], uint32(len(datos)))
	return append(b, datos...)
}

// uLaw es G.711: la mitad de tamaño y el navegador la toca tal cual.
func uLaw(s int16) byte {
	v, signo := int(s), 0
	if v < 0 {
		v, signo = -v, 0x80
	}
	v = min(v, 32635) + 132
	exp := 7
	for m := 0x4000; v&m == 0 && exp > 0; m >>= 1 {
		exp--
	}
	return ^byte(signo | exp<<4 | (v>>(exp+3))&0x0f)
}

// radioRegistro es lo que se escribe por carrera; los mismos guion, semilla y
// duraciones de clip dan los mismos bytes.
type radioRegistro struct {
	Principal   bool          `json:"principal"`
	Carrera     string        `json:"carrera"`
	Titulo      string        `json:"titulo"`
	Semilla     uint64        `json:"semilla"`
	Charla      string        `json:"charla"` // "", "low" o "high"
	Grabadas    int           `json:"grabadas"`
	Voces       int           `json:"voces"` // las que habrá: avisos por variantes
	Dura        int64         `json:"dura_ms"`
	VueltaM     float64       `json:"vuelta_m"`
	Vueltas     []radioVuelta `json:"vueltas"`
	Huecos      [][2]int64    `json:"huecos_ms"`
	Dichos      []radioDicho  `json:"dichos"`
	Descartados []radioTirado `json:"descartados"`
	Comparacion []radioFila   `json:"comparacion"`
}

type radioVuelta struct {
	N     int   `json:"n"`
	Desde int64 `json:"desde_ms"`
	Hasta int64 `json:"hasta_ms"`
}

func registro(g *guion, b *banco, semilla uint64, grabadas int) radioRegistro {
	r := radioRegistro{Principal: g.principal, Carrera: g.nombre, Titulo: g.titulo, Semilla: semilla, Charla: g.charla, Grabadas: grabadas,
		Voces: (len(engineer.Intents) + len(engineer.Extra)) * engineer.Variants, Dura: seg(g.dura).Milliseconds(),
		VueltaM: g.piloto.largo(), Huecos: [][2]int64{}, Dichos: b.dichos, Descartados: b.descartados, Comparacion: g.comparar(b)}
	for _, h := range g.hueco {
		r.Huecos = append(r.Huecos, [2]int64{seg(h.de).Milliseconds(), seg(h.a).Milliseconds()})
	}
	desde := 0.0
	for n := int(g.piloto.salida/g.piloto.largo()) + 1; desde < g.dura; n++ {
		hasta := min(g.dura, g.piloto.llega(float64(n)*g.piloto.largo()))
		r.Vueltas = append(r.Vueltas, radioVuelta{n, seg(desde).Milliseconds(), seg(hasta).Milliseconds()})
		desde = hasta
	}
	return r
}

//go:embed radio.html
var radioPagina string

func radioSimulada(args []string, salida io.Writer) error {
	f := flag.NewFlagSet("radio", flag.ContinueOnError)
	clipsDir := f.String("clips", "", "carpeta de voz, con es/<aviso>-<n>.wav (obligatoria; lo que falte queda mudo)")
	destino := f.String("salida", "", "carpeta donde escribir (obligatoria)")
	semilla := f.Uint64("semilla", 1, "repite la carrera")
	f.StringVar(&radioPistas, "pistas", radioPistas, "carpeta de trazados del Mapa")
	f.StringVar(&radioGrabacion, "grabacion", radioPlantilla, "corpus LMU del que sale la imagen")
	if err := f.Parse(args); err != nil {
		return err
	}
	if *clipsDir == "" || *destino == "" {
		return errors.New("hacen falta -clips y -salida")
	}
	clips, grabadasBase, err := cargarClips(*clipsDir)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(*destino, 0o700); err != nil {
		return err
	}
	var todas []radioRegistro
	mal := 0
	for _, g := range radioGuiones() {
		b, err := radioCorrer(g, *semilla, func(i engineer.Intent, v uint8) time.Duration {
			if c, hay := clips[claveClip{i, v}]; hay {
				return c.dura
			}
			return sinVoz
		})
		if err != nil {
			return fmt.Errorf("%s: %w", g.nombre, err)
		}
		grabadas := grabadasBase
		if g.estrategia {
			grabadas = len(clips)
		}
		r := registro(g, b, *semilla, grabadas)
		if g.estrategia {
			r.Voces = (len(engineer.Intents) + len(engineer.Extra) + len(clipsFase2())) * engineer.Variants
		}
		muestras := mezclar(g.dura, b.dichos, clips)
		pcm := make([]byte, 2*len(muestras))
		for i, v := range muestras {
			binary.LittleEndian.PutUint16(pcm[2*i:], uint16(v))
		}
		texto, err := json.MarshalIndent(r, "", " ")
		if err != nil {
			return err
		}
		if err := errors.Join(os.WriteFile(filepath.Join(*destino, g.nombre+".wav"), wavDe(1, 16, pcm), 0o600),
			os.WriteFile(filepath.Join(*destino, g.nombre+".json"), texto, 0o600)); err != nil {
			return err
		}
		todas = append(todas, r)
		for _, fila := range r.Comparacion {
			if !fila.Bien {
				mal++
			}
			fmt.Fprintf(salida, "%s %-28s esperado %7d dicho %7d bien=%-5v %s\n", g.nombre, fila.Aviso, fila.Esperado, fila.Dicho, fila.Bien, fila.Defecto)
		}
		fmt.Fprintf(salida, "%s: %d dichos, %d descartados\n", g.nombre, len(r.Dichos), len(r.Descartados))
	}
	// Cada clip va una sola vez, en µ-law; la página los coloca en su sitio.
	voces := map[string]string{}
	for clave, c := range clips {
		x := remuestrear(c.muestras, radioHz, paginaHz)
		b := make([]byte, len(x))
		for i, v := range x {
			b[i] = uLaw(v)
		}
		voces[nombreClip(clave.aviso, clave.variante)] = base64.StdEncoding.EncodeToString(b)
	}
	datos, err := json.Marshal(map[string]any{"hz": paginaHz, "clips": voces, "carreras": todas})
	if err != nil {
		return err
	}
	pagina := filepath.Join(*destino, "radio-carrera.html")
	if err := os.WriteFile(pagina, []byte(strings.Replace(radioPagina, "/*DATOS*/null", string(datos), 1)), 0o600); err != nil {
		return err
	}
	fmt.Fprintf(salida, "voces grabadas: %d de %d (fase 1 y extra: %d de %d)\npágina: %s\n",
		len(clips), (len(engineer.Intents)+len(engineer.Extra)+len(clipsFase2()))*engineer.Variants,
		grabadasBase, (len(engineer.Intents)+len(engineer.Extra))*engineer.Variants, pagina)
	// Con la voz grabada las duraciones cambian; quien comprueba es la prueba.
	if mal > 0 {
		fmt.Fprintf(salida, "%d líneas difieren del guion\n", mal)
	}
	return nil
}
