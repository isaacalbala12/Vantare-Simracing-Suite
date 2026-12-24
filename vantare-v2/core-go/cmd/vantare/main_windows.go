// Comando vantare: el lanzador de Vantare. Con --replay o --live antes de «--»
// arranca el núcleo en el propio proceso, sin derechos ni hijos (desarrollo).
package main

import (
	"context"
	"fmt"
	"os"
	"slices"

	"vantare/core/internal/app"
	"vantare/core/internal/ipc"
	"vantare/core/internal/ipc/pipe"
	"vantare/core/internal/runtimeservice"
	"vantare/core/internal/services"
	"vantare/core/internal/services/diagnostics"
	"vantare/core/internal/supervisor"
)

func main() {
	defer diagnostics.CapturePanic()
	os.Exit(run(os.Args[1:]))
}

func run(argv []string) int {
	if development(argv) {
		args, err := app.ParseArgs(argv)
		if err != nil {
			fmt.Fprintf(os.Stderr, "%v\n%s\n", err, app.Usage)
			return 2
		}
		ctx, stop := app.SignalContext(context.Background())
		defer stop()
		if err := app.Serve(ctx, args, nil); err != nil {
			fmt.Fprintln(os.Stderr, "vantare:", err)
			return 1
		}
		return 0
	}
	var engineer engineerFeed
	defer engineer.close()
	return wiring(&engineer).Execute(argv)
}

// development distingue el núcleo suelto de los argumentos del lanzador: los que
// van tras «--» son de los hijos.
func development(argv []string) bool {
	if end := slices.Index(argv, "--"); end >= 0 {
		argv = argv[:end]
	}
	return slices.Contains(argv, "--replay") || slices.Contains(argv, "--live")
}

// wiring une el supervisor con derechos, servicios, diagnóstico y el producto
// instalado (--root, --session y actualizaciones).
func wiring(engineer *engineerFeed) supervisor.Wiring {
	channel := services.Channel
	if channel == "" {
		channel = "development"
	}
	w := supervisor.Wiring{
		Version:       services.Version,
		Channel:       channel,
		StartHost:     startHost,
		StartResident: supervisor.StartResident,
		EngineerAllowed: func(photo, image string) (func() bool, error) {
			feed, err := ipc.ConnectFeed(photo, image)
			if err != nil {
				return nil, err
			}
			engineer.feed = feed
			return func() bool { return engineerAllowed(feed.Policy()) }, nil
		},
		DiagnosticsConfigured: diagnostics.Configured,
		AppStarted: func(version, channel string) {
			diagnostics.Record(diagnostics.Usage{Event: diagnostics.AppStarted, Version: version, Channel: channel})
		},
	}
	w.UseInstaller()
	return w
}

// engineerFeed retiene la suscripción de derechos hasta que el lanzador sale.
type engineerFeed struct{ feed *ipc.Feed }

func (e *engineerFeed) close() {
	if e.feed == nil {
		return
	}
	if err := e.feed.Close(); err != nil {
		fmt.Fprintln(os.Stderr, "vantare: derechos:", err)
	}
}

// Engineer solo arranca con un estado y un permiso de módulo vigentes.
func engineerAllowed(policy ipc.Policy) bool {
	return policy.Current() && policy.State.PermitsAccess() && policy.Engineer
}

func startHost(options supervisor.HostOptions) (supervisor.Worker, error) {
	host, err := runtimeservice.StartServicesHost(options.Photo, hostOptions(options))
	if err != nil {
		return nil, err
	}
	return host, nil
}

func hostOptions(options supervisor.HostOptions) runtimeservice.ServicesOptions {
	return runtimeservice.ServicesOptions{
		Binary:     options.Binary,
		Hub:        options.Hub,
		Core:       ipc.CoreLink{Pipe: options.RightsPipe, Image: options.Core, Nonce: options.Nonce},
		ReadPolicy: readPolicy,
	}
}

func readPolicy(core ipc.CoreLink, stop *pipe.Event) (ipc.Policy, error) {
	return ipc.RequestCore(core, ipc.ControlCommand{Command: ipc.ControlCommandRead}, stop)
}
