package updates

import (
	"bufio"
	"errors"
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"golang.org/x/sys/windows"

	"vantare/core/internal/guard"
)

const (
	pipeBuffer  = 1 << 20 // lo que cabe si este proceso se para un momento
	lineLimit   = 8 << 10
	queuedLines = 2048
	digestEvery = 10 * time.Second
	flushLimit  = 2 * time.Second
	flushMark   = "\x00vaciar "
)

// logPump es la salida de errores de un lanzador y de todos sus hijos: una
// tubería que este proceso vacía siempre.
//
// Quien escribe en ella nunca espera al disco ni ve un error suyo: un hilo solo
// lee y resume, otro solo escribe, y si el segundo se atasca las líneas se tiran
// y se cuentan. Solo habría espera con el proceso entero parado y más de
// pipeBuffer escrito. Si muere, sus hijos mueren con él (adoptSelfInJob): por eso
// la sesión tiene su propia tubería y no comparte la de la raíz.
type logPump struct {
	in     *os.File
	filter *logFilter
	lines  chan string
	lost   atomic.Int64
	marks  atomic.Int64
	mark   atomic.Int64  // la última marca leída
	wake   chan struct{} // hay marca nueva
	done   atomic.Int64  // la última con todo lo anterior escrito
}

// sink escribe un puñado de líneas.
type sink func(lines []string)

func startPump(rules []rule, to sink) (*logPump, error) {
	var r, w windows.Handle
	if err := windows.CreatePipe(&r, &w, nil, pipeBuffer); err != nil {
		return nil, err
	}
	p := &logPump{in: os.NewFile(uintptr(w), "registro"), filter: &logFilter{rules: rules},
		lines: make(chan string, queuedLines), wake: make(chan struct{}, 1)}
	guard.Go("lectura del registro", func() { p.read(os.NewFile(uintptr(r), "registro")) })
	guard.Go("escritura del registro", func() { p.write(to) })
	return p, nil
}

// use pone la tubería como salida de este proceso y de los hijos que arranque.
func (p *logPump) use() {
	os.Stdout, os.Stderr = p.in, p.in
	log.SetOutput(p.in)
}

func (p *logPump) read(from *os.File) {
	defer close(p.lines)
	defer from.Close()
	lines := bufio.NewReaderSize(from, lineLimit)
	whole := true // lo siguiente empieza línea
	for {
		part, err := lines.ReadSlice('\n')
		if whole {
			p.safely(func() { p.take(string(part)) })
		}
		whole = !errors.Is(err, bufio.ErrBufferFull) // el resto de una enorme se tira
		if err != nil && whole {
			return
		}
	}
}

func (p *logPump) take(line string) {
	line, mark, marked := strings.Cut(line, flushMark)
	if strings.TrimSpace(line) != "" {
		p.queue(p.filter.add(line, time.Now()))
	}
	if !marked {
		return
	}
	p.queue(p.filter.flush())
	if n, err := strconv.ParseInt(strings.TrimSpace(mark), 10, 64); err == nil {
		p.mark.Store(n)
		select {
		case p.wake <- struct{}{}:
		default:
		}
	}
}

func (p *logPump) queue(lines []string) {
	for _, line := range lines {
		select {
		case p.lines <- line:
		default:
			p.lost.Add(1)
		}
	}
}

func (p *logPump) write(to sink) {
	clock := time.NewTicker(digestEvery)
	defer clock.Stop()
	for {
		var lines []string
		open := true
		select {
		case <-clock.C:
			lines = p.filter.expire(time.Now())
		case <-p.wake:
		case line, more := <-p.lines:
			if open = more; more {
				lines = append(lines, line)
			}
		}
		mark := p.mark.Load() // antes de vaciar: lo de delante ya está en la cola
		for more := open; more && len(lines) < queuedLines; {
			select {
			case line, ok := <-p.lines:
				if open, more = ok, ok; ok {
					lines = append(lines, line)
				}
			default:
				more = false
			}
		}
		if !open {
			lines = append(lines, p.filter.flush()...)
		}
		if n := p.lost.Swap(0); n > 0 {
			lines = append(lines, fmt.Sprintf("vantare: registro: %d líneas perdidas", n))
		}
		if len(lines) > 0 {
			p.safely(func() { to(lines) })
		}
		p.done.Store(mark)
		if !open {
			return
		}
	}
}

// Un pánico al escribir no puede dejar de vaciar la tubería.
func (p *logPump) safely(do func()) {
	defer func() { _ = recover() }()
	do()
}

// flush espera a que lo escrito hasta ahora esté en su sitio, con un plazo.
func (p *logPump) flush() {
	mark := p.marks.Add(1)
	guard.Go("cierre del registro", func() { _, _ = fmt.Fprintf(p.in, "%s%d\n", flushMark, mark) })
	for late := time.Now().Add(flushLimit); p.done.Load() < mark && time.Now().Before(late); {
		time.Sleep(time.Millisecond)
	}
}
