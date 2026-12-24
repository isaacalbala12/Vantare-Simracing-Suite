package updates

import (
	"bufio"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func startLog(t *testing.T, folder string) (*logPump, *logFile) {
	t.Helper()
	file := &logFile{folder: folder}
	pump, err := startPump(personal(shortPath), file.append)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pump.in.Close() })
	return pump, file
}

func content(t *testing.T, folder string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(folder, "vantare.log"))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// Con el archivo imposible de escribir, un hijo acaba bien; al poder, se dice
// cuántas faltan.
func TestALogThatCannotBeWrittenIsNotTheChildrensProblem(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "logs")
	if err := os.WriteFile(folder, nil, 0o600); err != nil { // un archivo donde va la carpeta
		t.Fatal(err)
	}
	pump, _ := startLog(t, folder)
	child := exec.Command("cmd.exe", "/c", "echo uno 1>&2 && echo dos 1>&2")
	child.Stderr = pump.in
	if err := child.Run(); err != nil {
		t.Fatal("el hijo ha visto el fallo:", err)
	}
	pump.flush()
	if err := os.Remove(folder); err != nil {
		t.Fatal(err)
	}
	fmt.Fprintln(pump.in, "tres")
	pump.flush()
	if got := content(t, folder); !strings.Contains(got, "2 líneas sin escribir") || !strings.Contains(got, "tres") {
		t.Fatalf("%q", got)
	}
}

// El tope vale mientras corre, no solo al abrir.
func TestTheLogHasALimitWhileRunning(t *testing.T) {
	folder := t.TempDir()
	pump, _ := startLog(t, folder)
	out := bufio.NewWriterSize(pump.in, 64<<10)
	for i := range 5000 {
		// Sin cifras: son líneas distintas de verdad.
		fmt.Fprintf(out, "%s %s\n", strings.Map(func(r rune) rune { return r - '0' + 'a' }, fmt.Sprint(i)), strings.Repeat("x", 800))
		if i%200 == 0 {
			out.Flush()
			pump.flush()
		}
	}
	out.Flush()
	pump.flush()
	for _, name := range []string{"vantare.log", "vantare.1.log"} {
		info, err := os.Stat(filepath.Join(folder, name))
		if err != nil || info.Size() == 0 || info.Size() > logLimit {
			t.Fatal(name, info, err)
		}
	}
	if files, _ := os.ReadDir(folder); len(files) != 2 {
		t.Fatal(files)
	}
}

// Si alguien impide girarlo, el tope manda igual.
func TestALogHeldOpenStillHasALimit(t *testing.T) {
	folder := t.TempDir()
	path := filepath.Join(folder, "vantare.log")
	name, _ := windows.UTF16PtrFromString(path)
	held, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.CREATE_NEW, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(held)
	file := &logFile{folder: folder}
	for i := range 80 {
		file.append([]string{strings.Repeat(string(rune('a'+i%20)), 64<<10)})
	}
	if info, err := os.Stat(path); err != nil || info.Size() < logLimit || info.Size() > 2*logLimit+128<<10 {
		t.Fatal(info.Size(), err)
	}
	if file.lost == 0 {
		t.Fatal("no cuenta lo que tira")
	}
}

type stuck struct {
	hold   chan struct{}
	writes atomic.Int64
}

func (s *stuck) write([]string) { s.writes.Add(1); <-s.hold }

// Lo que garantiza que un hijo no se bloquea: se lee siempre, aunque escribir no
// vuelva nunca.
func TestAStuckDiskNeverBlocksWhoeverWrites(t *testing.T) {
	to := &stuck{hold: make(chan struct{})}
	pump, err := startPump(nil, to.write)
	if err != nil {
		t.Fatal(err)
	}
	defer pump.in.Close()
	defer close(to.hold)
	written := make(chan struct{})
	go func() {
		defer close(written)
		letters := func(r rune) rune { return r - '0' + 'a' } // sin cifras: distintas de verdad
		for i := range 20_000 {                               // veinte veces lo que cabe en la tubería
			pump.in.WriteString(strings.Map(letters, fmt.Sprintf("%01000d", i)) + "\n")
		}
	}()
	select {
	case <-written:
	case <-time.After(20 * time.Second):
		t.Fatal("quien escribe se ha quedado esperando")
	}
	if to.writes.Load() != 1 || pump.lost.Load() == 0 {
		t.Fatal("el disco no estaba atascado", to.writes.Load(), pump.lost.Load())
	}
	start := time.Now()
	pump.flush()
	if time.Since(start) > flushLimit+time.Second {
		t.Fatal("cerrar espera al disco sin plazo")
	}
}

type panics struct {
	lines []string
	mu    sync.Mutex
}

func (p *panics) write(lines []string) {
	if lines[0] == "mal" {
		panic("de prueba")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.lines = append(p.lines, lines...)
}

func TestThePumpSurvivesAPanicAHugeLineAndNoise(t *testing.T) {
	to := &panics{}
	pump, err := startPump(nil, to.write)
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprintln(pump.in, "mal")
	pump.flush()
	fmt.Fprintln(pump.in, strings.Repeat("g", 100<<10))
	fmt.Fprint(pump.in, "\n\n  \nbuena\nsin acabar")
	pump.in.Close()
	for range 200 {
		to.mu.Lock()
		n := len(to.lines)
		to.mu.Unlock()
		if n == 3 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	to.mu.Lock()
	defer to.mu.Unlock()
	if len(to.lines) != 3 || len(to.lines[0]) != lineLimit || to.lines[1] != "buena" || to.lines[2] != "sin acabar" {
		t.Fatalf("%d líneas", len(to.lines))
	}
}

// La cadena de verdad, con procesos: raíz, sesión y un hijo que sigue
// escribiendo cuando la raíz ya ha muerto.
func logChain() {
	switch os.Getenv("LOG_CHAIN") {
	case "root":
		os.Stderr.Close()
		keepLog(os.Getenv("LOG_ROOT"), "9.9.9")
		if os.Getenv("LOG_CRASH") != "" {
			home, _ := os.UserHomeDir()
			panic("cae la raíz en " + home)
		}
		log.Print("con log")
		session := exec.Command(os.Args[0])
		session.Env = append(os.Environ(), "LOG_CHAIN=session")
		session.Stdout, session.Stderr = os.Stdout, os.Stderr
		if session.Start() != nil {
			os.Exit(3)
		}
		if os.Getenv("LOG_DIE") == "" {
			session.Wait()
		} else {
			for !exists("escribiendo") {
				time.Sleep(5 * time.Millisecond)
			}
			FlushLog()
			process, _ := windows.GetCurrentProcess()
			windows.TerminateProcess(process, 9)
		}
		FlushLog()
		os.Exit(0)
	case "session":
		relayLog()
		child := exec.Command(os.Args[0])
		child.Env = append(os.Environ(), "LOG_CHAIN=child")
		child.Stdout, child.Stderr = os.Stdout, os.Stderr
		result := "bien"
		if err := child.Run(); err != nil {
			result = err.Error()
		}
		logf("el hijo ha acabado %s", result)
		FlushLog()
		os.WriteFile(signal("fin"), []byte(result), 0o600)
		if os.Getenv("LOG_PANIC") != "" {
			panic("cae la sesión")
		}
		os.Exit(0)
	case "child": // como Rust: a la primera escritura que falla, se cae
		say := func(text string) {
			if _, err := os.Stderr.WriteString(text + "\n"); err != nil {
				os.Exit(101)
			}
		}
		say("del hijo")
		os.WriteFile(signal("escribiendo"), nil, 0o600)
		if os.Getenv("LOG_DIE") != "" {
			for !exists("muerta") {
				time.Sleep(5 * time.Millisecond)
			}
		}
		for range 3000 {
			say(strings.Repeat("y", 1000))
		}
		os.Exit(0)
	}
}

func signal(name string) string { return filepath.Join(os.Getenv("LOG_ROOT"), name) }
func exists(name string) bool   { _, err := os.Stat(signal(name)); return err == nil }

func chain(t *testing.T, extra ...string) string {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, ".vantare-native"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(append(os.Environ(), "LOG_CHAIN=root", "LOG_ROOT="+root), extra...)
	_ = cmd.Run()
	if err := os.WriteFile(filepath.Join(root, "muerta"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for range 500 {
		if raw, err := os.ReadFile(filepath.Join(root, "fin")); err == nil && len(raw) > 0 {
			if string(raw) != "bien" {
				t.Fatalf("el hijo se ha caído: %s", raw)
			}
			return content(t, filepath.Join(root, "logs"))
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("la sesión no ha acabado")
	return ""
}

func TestTheWholeChainWritesOneLog(t *testing.T) {
	got := chain(t)
	for _, want := range []string{"=== Vantare 9.9.9", "con log", "del hijo", "(repetida 2990 veces más) yyy", "el hijo ha acabado bien"} {
		if !strings.Contains(got, want) {
			t.Errorf("falta %q en %.600q", want, got)
		}
	}
	for _, line := range strings.Split(strings.TrimSpace(got), "\n") {
		if _, err := time.Parse("2006-01-02 15:04:05", line[:min(19, len(line))]); err != nil {
			t.Fatalf("línea sin hora: %.80q", line)
		}
	}
	if strings.Contains(got, flushMark) {
		t.Fatal("se ha escrito la marca de cierre")
	}
}

func TestTheChildrenOutliveADeadRoot(t *testing.T) { chain(t, "LOG_DIE=1") }

func TestAPanicOfTheSessionIsInTheLog(t *testing.T) {
	if got := chain(t, "LOG_PANIC=1"); !strings.Contains(got, "panic: cae la sesión") {
		t.Fatalf("%.900q", got)
	}
}

// Un pánico sin recoger del propio lanzador sale en el arranque siguiente.
func TestACrashOfTheRootIsInTheNextLog(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, ".vantare-native"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, crash := range []string{"LOG_CRASH=1", "LOG_CRASH="} {
		cmd := exec.Command(os.Args[0])
		cmd.Env = append(os.Environ(), "LOG_CHAIN=root", "LOG_ROOT="+root, crash)
		if err := cmd.Run(); (err != nil) != (crash == "LOG_CRASH=1") {
			t.Fatal(crash, err)
		}
	}
	got := content(t, filepath.Join(root, "logs"))
	if !strings.Contains(got, `panic: cae la raíz en %USERPROFILE%`) || !strings.Contains(got, "log_pump_windows_test.go") {
		t.Fatalf("%.900q", got)
	}
	if raw, err := os.ReadFile(filepath.Join(root, "logs", "vantare.panic")); err != nil || len(raw) != 0 {
		t.Fatal("se contaría otra vez", err)
	}
}
