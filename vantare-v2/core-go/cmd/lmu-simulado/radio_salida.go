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
	"os"
	"path/filepath"
	"strings"
	"time"

	"vantare/core/internal/engineer"
)

// radioClips es el nombre de cada clip sin voz ni extensión.
var radioClips = map[engineer.Intent]string{
	engineer.CarLeft: "01-izquierda", engineer.CarRight: "02-derecha", engineer.ThreeWide: "03-tres",
	engineer.Yellow: "04-amarilla", engineer.Blue: "05-azul", engineer.FuelHalf: "06-medio", engineer.FuelTwo: "07-dos",
	engineer.FuelOne: "08-uno", engineer.LapCompleted: "09-vuelta", engineer.PitEntry: "10-entrando",
	engineer.EngageLimiter: "11-pon", engineer.DisengageLimiter: "12-quita", engineer.PitExit: "13-fuera",
}

const radioHz = 24000

type clip struct {
	muestras []int16
	dura     time.Duration
}

// cargarClips lee la voz y le pone la radio del producto.
func cargarClips(dir, voz string) (map[engineer.Intent]clip, error) {
	clips := map[engineer.Intent]clip{}
	for intent, nombre := range radioClips {
		ruta := filepath.Join(dir, nombre+"_"+voz+".wav")
		b, err := os.ReadFile(ruta)
		if err != nil {
			return nil, err
		}
		wav, dura, err := engineer.RadioWAV(b, radioRuido)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", ruta, err)
		}
		le := binary.LittleEndian
		if le.Uint16(wav[22:]) != 1 || le.Uint32(wav[24:]) != radioHz {
			return nil, errors.New(ruta + ": hace falta mono a 24 kHz")
		}
		muestras := make([]int16, (len(wav)-44)/2)
		for i := range muestras {
			muestras[i] = int16(le.Uint16(wav[44+2*i:]))
		}
		clips[intent] = clip{muestras, dura}
	}
	return clips, nil
}

// mezclar pone cada aviso en su sitio y lo corta donde se cortó.
func mezclar(dura float64, dichos []radioDicho, clips map[engineer.Intent]clip) []int16 {
	pista := make([]int16, int(dura*radioHz))
	const caida = radioHz / 200 // 5 ms para que un corte no chasquee
	for _, d := range dichos {
		m := clips[d.intent].muestras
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
	Carrera     string        `json:"carrera"`
	Titulo      string        `json:"titulo"`
	Semilla     uint64        `json:"semilla"`
	Voz         string        `json:"voz"`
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

func registro(g *guion, b *banco, semilla uint64, voz string) radioRegistro {
	r := radioRegistro{Carrera: g.nombre, Titulo: g.titulo, Semilla: semilla, Voz: voz, Dura: seg(g.dura).Milliseconds(),
		VueltaM: radioVueltaM, Huecos: [][2]int64{}, Dichos: b.dichos, Descartados: b.descartados, Comparacion: g.comparar(b)}
	for _, h := range g.hueco {
		r.Huecos = append(r.Huecos, [2]int64{seg(h.de).Milliseconds(), seg(h.a).Milliseconds()})
	}
	desde := 0.0
	for n := int(g.piloto.salida/radioVueltaM) + 1; desde < g.dura; n++ {
		hasta := min(g.dura, g.piloto.llega(float64(n)*radioVueltaM))
		r.Vueltas = append(r.Vueltas, radioVuelta{n, seg(desde).Milliseconds(), seg(hasta).Milliseconds()})
		desde = hasta
	}
	return r
}

//go:embed radio.html
var radioPagina string

func radioSimulada(args []string, salida io.Writer) error {
	f := flag.NewFlagSet("radio", flag.ContinueOnError)
	clipsDir := f.String("clips", "", "carpeta con NN-nombre_VOZ.wav (obligatoria)")
	voz := f.String("voz", "K", "sufijo de la voz de los clips")
	destino := f.String("salida", "", "carpeta donde escribir (obligatoria)")
	semilla := f.Uint64("semilla", 1, "repite la carrera")
	f.StringVar(&radioGrabacion, "grabacion", radioPlantilla, "corpus LMU del que sale la imagen")
	if err := f.Parse(args); err != nil {
		return err
	}
	if *clipsDir == "" || *destino == "" {
		return errors.New("hacen falta -clips y -salida")
	}
	clips, err := cargarClips(*clipsDir, *voz)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(*destino, 0o700); err != nil {
		return err
	}
	type carreraPagina struct {
		radioRegistro
		Audio string `json:"audio"`
	}
	var todas []carreraPagina
	mal := 0
	for _, g := range radioGuiones() {
		b, err := radioCorrer(g, *semilla, func(i engineer.Intent) time.Duration { return clips[i].dura })
		if err != nil {
			return fmt.Errorf("%s: %w", g.nombre, err)
		}
		r := registro(g, b, *semilla, *voz)
		muestras := mezclar(g.dura, b.dichos, clips)
		pcm, comprimido := make([]byte, 2*len(muestras)), make([]byte, len(muestras))
		for i, v := range muestras {
			binary.LittleEndian.PutUint16(pcm[2*i:], uint16(v))
			comprimido[i] = uLaw(v)
		}
		texto, err := json.MarshalIndent(r, "", " ")
		if err != nil {
			return err
		}
		if err := errors.Join(os.WriteFile(filepath.Join(*destino, g.nombre+".wav"), wavDe(1, 16, pcm), 0o600),
			os.WriteFile(filepath.Join(*destino, g.nombre+".json"), texto, 0o600)); err != nil {
			return err
		}
		todas = append(todas, carreraPagina{r, base64.StdEncoding.EncodeToString(wavDe(7, 8, comprimido))})
		for _, fila := range r.Comparacion {
			if !fila.Bien {
				mal++
			}
			fmt.Fprintf(salida, "%s %-28s esperado %7d dicho %7d bien=%-5v %s\n", g.nombre, fila.Aviso, fila.Esperado, fila.Dicho, fila.Bien, fila.Defecto)
		}
		fmt.Fprintf(salida, "%s: %d dichos, %d descartados\n", g.nombre, len(r.Dichos), len(r.Descartados))
	}
	datos, err := json.Marshal(todas)
	if err != nil {
		return err
	}
	pagina := filepath.Join(*destino, "radio-carrera.html")
	if err := os.WriteFile(pagina, []byte(strings.Replace(radioPagina, "/*DATOS*/[]", string(datos), 1)), 0o600); err != nil {
		return err
	}
	fmt.Fprintln(salida, "página:", pagina)
	if mal > 0 {
		return fmt.Errorf("%d líneas no coinciden con el guion", mal)
	}
	return nil
}
