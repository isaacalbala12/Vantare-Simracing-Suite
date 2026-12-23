package app

import (
	"context"
	"os"
	"os/signal"
	"syscall"
	"time"

	"vantare/core/internal/guard"
)

// shutdownDeadline: si el cierre ordenado tras una señal no termina, el proceso
// sale. Windows da unos 5 s tras cerrar la consola.
const shutdownDeadline = 4 * time.Second

// SignalContext se cancela con Ctrl+C, Ctrl+Break, cerrar la consola, cerrar
// sesión o apagar (runtime/src/shutdown.rs).
func SignalContext(parent context.Context) (context.Context, context.CancelFunc) {
	ctx, stop := signal.NotifyContext(parent, os.Interrupt, syscall.SIGTERM)
	ctx, cancel := context.WithCancel(ctx)
	finished := make(chan struct{})
	signaled := make(chan os.Signal, 1)
	signal.Notify(signaled, os.Interrupt, syscall.SIGTERM)
	guard.Go("señales", func() { forceExit(finished, signaled, time.After, os.Exit) })
	return ctx, func() {
		signal.Stop(signaled)
		close(finished)
		cancel()
		stop()
	}
}

// forceExit sale si tras una señal el cierre no termina en el plazo.
func forceExit(finished <-chan struct{}, signaled <-chan os.Signal, after func(time.Duration) <-chan time.Time, exit func(int)) {
	select {
	case <-finished:
	case <-signaled:
		select {
		case <-finished:
		case <-after(shutdownDeadline):
			exit(1)
		}
	}
}
