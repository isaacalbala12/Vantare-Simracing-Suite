// lmu-simulado se hace pasar por Le Mans Ultimate ante el núcleo de Vantare:
// crea LMU_Data y sirve su REST local con una carrera sin fin. Es una
// herramienta de desarrollo y nunca va en el instalador. «volcar» hace lo
// contrario: lee el LMU de verdad y apunta sus campos crudos.
//
// El núcleo solo lee de un proceso llamado «Le Mans Ultimate.exe» con una
// versión verificada, así que el programa se copia a su lado con ese nombre y
// ese recurso de versión y vigila a la copia; «cerrar el juego» es terminarla.
package main

import (
	"bufio"
	"encoding/binary"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	nombreLMU    = "Le Mans Ultimate.exe"
	puertoREST   = "127.0.0.1:6397"
	codigoCerrar = 3 // la copia pide que se la vuelva a abrir
)

var (
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")
	qpc      = kernel32.NewProc("QueryPerformanceCounter")
	qpf      = kernel32.NewProc("QueryPerformanceFrequency")
)

// ahora es el contador de alta resolución, común a todos los procesos.
func ahora() time.Duration {
	var n, f int64
	qpc.Call(uintptr(unsafe.Pointer(&n)))
	qpf.Call(uintptr(unsafe.Pointer(&f)))
	return time.Duration(float64(n) / float64(f) * 1e9)
}

type opciones struct {
	grabacion, marcas string
	semilla           uint64
	cambios, duracion time.Duration
	periodo           time.Duration
	coches            int
	numeroCambio      int
	final             time.Duration
	circuito, trazado string
	largo             float64
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "estrategia" {
		salir(estrategia(os.Args[2:], os.Stdout))
	}
	if len(os.Args) > 1 && os.Args[1] == "radio" {
		salir(radioSimulada(os.Args[2:], os.Stdout))
	}
	if len(os.Args) > 1 && os.Args[1] == "recta" {
		salir(radioRecta(os.Stdout))
	}
	if len(os.Args) > 1 && os.Args[1] == "sonda" {
		salir(sonda(os.Args[2:]))
	}
	if len(os.Args) > 1 && os.Args[1] == "volcar" {
		salir(volcar(os.Args[2:]))
	}
	var o opciones
	var hijo bool
	flag.StringVar(&o.grabacion, "grabacion", "testdata/rust-port/lmu47-high-rate-60s.tar.gz", "corpus LMU de 47 coches del que salen circuito y nombres")
	flag.StringVar(&o.marcas, "marcas", "", "archivo donde anotar cuándo se escribe cada instante (para medir retraso)")
	flag.Uint64Var(&o.semilla, "semilla", 1, "repite la carrera")
	flag.DurationVar(&o.cambios, "cambios", 0, "cada cuánto forzar cambio de sesión, pausa, menú o cierre y reapertura")
	flag.DurationVar(&o.duracion, "duracion", 0, "cierre automático (0: hasta Ctrl+C)")
	flag.IntVar(&o.coches, "coches", 0, "coches en pista, de 47 a 104 (0: los de la grabación)")
	flag.DurationVar(&o.periodo, "periodo", time.Second/60, "cada cuánto se escribe la imagen; uno distinto del núcleo recorre todos los desfases")
	flag.DurationVar(&o.final, "final", 0, "cada cuánto acaba una sesión, con su bandera a cuadros (0: no acaba)")
	flag.StringVar(&o.trazado, "trazado", "", "trazado de verdad: un .bin de native/compositor/src/widgets/track_map/pistas (vacío: uno inventado)")
	flag.StringVar(&o.circuito, "circuito", "", "nombre del circuito (vacío: el de la grabación)")
	flag.Float64Var(&o.largo, "largo", 0, "longitud del circuito en metros (0: la de la grabación)")
	flag.BoolVar(&hijo, "hijo", false, "uso interno: la copia que hace de juego")
	flag.IntVar(&o.numeroCambio, "cambio", 0, "uso interno: cambios ya hechos")
	flag.Parse()
	if hijo {
		salir(jugar(o))
	}
	salir(vigilar(o))
}

func salir(err error) {
	var codigo codigoSalida
	switch {
	case errors.As(err, &codigo):
		os.Exit(int(codigo))
	case err != nil:
		fmt.Fprintln(os.Stderr, "lmu-simulado:", err)
		os.Exit(1)
	}
	os.Exit(0)
}

type codigoSalida int

func (c codigoSalida) Error() string { return fmt.Sprintf("código %d", int(c)) }

// otroLMU dice si hay un proceso llamado como el juego aparte de este.
func otroLMU() (bool, error) {
	foto, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return false, err
	}
	defer windows.CloseHandle(foto)
	entrada := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for err = windows.Process32First(foto, &entrada); err == nil; err = windows.Process32Next(foto, &entrada) {
		if strings.EqualFold(windows.UTF16ToString(entrada.ExeFile[:]), nombreLMU) && entrada.ProcessID != uint32(os.Getpid()) {
			return true, nil
		}
	}
	if !errors.Is(err, windows.ERROR_NO_MORE_FILES) {
		return false, err
	}
	return false, nil
}

// vigilar prepara la copia «Le Mans Ultimate.exe», la arranca y la reabre.
func vigilar(o opciones) error {
	if hay, err := otroLMU(); err != nil || hay {
		return errors.Join(err, errors.New("hay un «"+nombreLMU+"» abierto: no arranco"))
	}
	yo, err := os.Executable()
	if err != nil {
		return err
	}
	copia := filepath.Join(filepath.Dir(yo), "lmu-simulado-juego", nombreLMU)
	if err := prepararCopia(yo, copia); err != nil {
		return err
	}
	var fin <-chan time.Time
	if o.duracion > 0 {
		fin = time.After(o.duracion)
	}
	for {
		orden := exec.Command(copia, "-hijo", "-grabacion", o.grabacion, "-marcas", o.marcas,
			"-coches", fmt.Sprint(o.coches), "-periodo", o.periodo.String(), "-semilla", fmt.Sprint(o.semilla), "-cambios", o.cambios.String(), "-cambio", fmt.Sprint(o.numeroCambio), "-final", o.final.String(),
			"-trazado", o.trazado, "-circuito", o.circuito, "-largo", fmt.Sprint(o.largo))
		orden.Stdout, orden.Stderr = os.Stdout, os.Stderr
		entrada, err := orden.StdinPipe()
		if err != nil {
			return err
		}
		if err := orden.Start(); err != nil {
			return err
		}
		fmt.Println("juego simulado pid", orden.Process.Pid)
		acabado := make(chan error, 1)
		go func() { acabado <- orden.Wait() }()
		select {
		case <-fin:
			return errors.Join(entrada.Close(), <-acabado)
		case err := <-acabado:
			var salida *exec.ExitError
			if !errors.As(err, &salida) || salida.ExitCode() != codigoCerrar {
				return err
			}
			fmt.Println("juego cerrado; se reabre en 20 s")
			select {
			case <-fin:
				return nil
			case <-time.After(20 * time.Second):
			}
			o.semilla++
			o.numeroCambio++
		}
	}
}

func prepararCopia(origen, copia string) error {
	if err := os.MkdirAll(filepath.Dir(copia), 0o755); err != nil {
		return err
	}
	datos, err := os.ReadFile(origen)
	if err != nil {
		return err
	}
	if err := os.WriteFile(copia, datos, 0o755); err != nil {
		return err
	}
	return ponerVersion(copia, 1, 4, 2, 0)
}

// ponerVersion añade un VS_VERSION_INFO mínimo: la parte fija, que es lo único
// que lee el núcleo.
func ponerVersion(archivo string, a, b, c, d uint32) error {
	bloque := make([]byte, 92)
	le := binary.LittleEndian
	le.PutUint16(bloque, uint16(len(bloque)))
	le.PutUint16(bloque[2:], 52)
	for i, r := range "VS_VERSION_INFO" {
		le.PutUint16(bloque[6+2*i:], uint16(r))
	}
	for i, v := range []uint32{0xfeef04bd, 0x10000, a<<16 | b, c<<16 | d, a<<16 | b, c<<16 | d, 0x3f, 0, 0x40004, 1} {
		le.PutUint32(bloque[40+4*i:], v)
	}
	ruta, err := windows.UTF16PtrFromString(archivo)
	if err != nil {
		return err
	}
	h, _, err := kernel32.NewProc("BeginUpdateResourceW").Call(uintptr(unsafe.Pointer(ruta)), 0)
	if h == 0 {
		return err
	}
	const rtVersion, ingles = 16, 0x0409
	ok, _, err := kernel32.NewProc("UpdateResourceW").Call(h, rtVersion, 1, ingles, uintptr(unsafe.Pointer(&bloque[0])), uintptr(len(bloque)))
	if ok == 0 {
		return err
	}
	if ok, _, err = kernel32.NewProc("EndUpdateResourceW").Call(h, 0); ok == 0 {
		return err
	}
	return nil
}

// crearMemoria crea LMU_Data; si ya existe no la toca.
func crearMemoria() ([]byte, func(), error) {
	nombre, err := windows.UTF16PtrFromString("LMU_Data")
	if err != nil {
		return nil, nil, err
	}
	h, err := windows.CreateFileMapping(windows.InvalidHandle, nil, windows.PAGE_READWRITE, 0, tamano, nombre)
	if err != nil {
		if h != 0 {
			windows.CloseHandle(h)
		}
		return nil, nil, fmt.Errorf("LMU_Data ya existe o no se puede crear: %w", err)
	}
	direccion, err := windows.MapViewOfFile(h, windows.FILE_MAP_WRITE, 0, 0, tamano)
	if err != nil {
		windows.CloseHandle(h)
		return nil, nil, err
	}
	vista := unsafe.Slice(*(**byte)(unsafe.Pointer(&direccion)), tamano)
	return vista, func() {
		windows.UnmapViewOfFile(direccion)
		windows.CloseHandle(h)
	}, nil
}

type documentos struct{ parrilla, sesion, verdad, garaje, estimacion []byte }

// servir publica el REST en el puerto de LMU; devuelve error si está ocupado.
func servir(actual *atomic.Pointer[documentos]) (*http.Server, error) {
	if c, err := net.DialTimeout("tcp4", puertoREST, time.Second); err == nil {
		_ = c.Close()
		return nil, errors.New("el puerto " + puertoREST + " ya está servido")
	}
	oyente, err := net.Listen("tcp4", puertoREST)
	if err != nil {
		return nil, fmt.Errorf("el puerto %s está ocupado: %w", puertoREST, err)
	}
	rutas := http.NewServeMux()
	responder := func(ruta string, cual func(*documentos) []byte) {
		rutas.HandleFunc("GET "+ruta, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(cual(actual.Load()))
		})
	}
	responder("/rest/watch/standings", func(d *documentos) []byte { return d.parrilla })
	responder("/rest/watch/sessionInfo", func(d *documentos) []byte { return d.sesion })
	responder("/rest/garage/UIScreen/DriverHandOffStintEnd", func(d *documentos) []byte { return d.garaje })
	responder("/rest/strategy/pitstop-estimate", func(d *documentos) []byte { return d.estimacion })
	responder("/simulado/vecinos", func(d *documentos) []byte { return d.verdad }) // no existe en LMU
	servidor := &http.Server{Handler: rutas, ReadHeaderTimeout: time.Second}
	go func() { _ = servidor.Serve(oyente) }()
	return servidor, nil
}

// jugar es la copia que hace de juego hasta que se cierra su entrada.
func jugar(o opciones) error {
	if hay, err := otroLMU(); err != nil || hay {
		return errors.Join(err, errors.New("hay otro «"+nombreLMU+"» abierto: no arranco"))
	}
	p, err := cargarPlantilla(o.grabacion)
	if err != nil {
		return err
	}
	if err := p.cambiarCircuito(o.circuito, o.largo, o.trazado); err != nil {
		return err
	}
	if o.coches != 0 {
		if err := p.ampliar(o.coches); err != nil {
			return err
		}
	}
	// Al reabrir, un lector puede tardar un momento en soltar la memoria vieja.
	vista, cerrar, err := crearMemoria()
	for i := 0; err != nil && o.numeroCambio > 0 && i < 30; i++ {
		time.Sleep(time.Second)
		vista, cerrar, err = crearMemoria()
	}
	if err != nil {
		return err
	}
	defer cerrar()
	const enCarrera = 10
	nueva := func(semilla uint64, numero int32) *carrera {
		r := nuevaCarrera(p, semilla, numero)
		if o.final > 0 {
			r.acabaEn(o.final.Seconds(), 0)
		}
		return r
	}
	r := nueva(o.semilla, enCarrera)
	var actual atomic.Pointer[documentos]
	publicar := func() {
		copy(vista, r.imagen)
		if r.cambioED {
			actual.Store(&documentos{r.parrilla, r.sesionREST, r.verdad, r.garaje, r.estimacion})
		}
	}
	publicar()
	servidor, err := servir(&actual)
	if err != nil {
		return err
	}
	defer servidor.Close()

	var anotar *bufio.Writer
	if o.marcas != "" {
		archivo, err := os.OpenFile(o.marcas, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			return err
		}
		defer archivo.Close()
		anotar = bufio.NewWriter(archivo)
	}
	cerrado := make(chan struct{})
	go func() {
		_, _ = io.Copy(io.Discard, os.Stdin)
		close(cerrado)
	}()
	reloj := time.NewTicker(o.periodo)
	defer reloj.Stop()

	// Los cambios rotan: sesión, pausa, menú y cierre.
	var proximo, finEstado <-chan time.Time
	if o.cambios > 0 {
		proximo = time.After(o.cambios)
	}
	estado, cambio, sesion := "", o.numeroCambio, 0
	duraEstado := min(20*time.Second, max(o.cambios/2, time.Second))
	for {
		select {
		case <-cerrado:
			return nil
		case <-proximo:
			proximo = time.After(o.cambios)
			que := [...]string{"sesion", "pausa", "menu", "cierre"}[cambio%4]
			fmt.Println(time.Now().Format("15:04:05"), "cambio:", que)
			switch que {
			case "sesion":
				sesion++
				r = nueva(o.semilla+uint64(cambio)+1, [...]int32{enCarrera, 5, 1}[sesion%3])
				publicar()
			case "pausa":
				estado, finEstado = que, time.After(duraEstado)
			case "menu":
				estado, finEstado = que, time.After(duraEstado)
				r.menu()
				publicar()
			case "cierre":
				return codigoSalida(codigoCerrar)
			}
			cambio++
		case <-finEstado:
			if estado == "menu" {
				r = nueva(o.semilla+uint64(cambio)+1, r.numero)
				publicar()
			}
			fmt.Println(time.Now().Format("15:04:05"), "fin de", estado)
			estado = ""
		case <-reloj.C:
			if estado != "" {
				continue
			}
			r.avanzar()
			publicar()
			if anotar != nil {
				// El combustible del jugador cambia en cada escritura: identifica la imagen.
				fmt.Fprintf(anotar, "%.9f %d %v\n", r.reloj, ahora().Nanoseconds(), r.coches[r.jugador].combustible)
				if err := anotar.Flush(); err != nil {
					return err
				}
			}
		}
	}
}
