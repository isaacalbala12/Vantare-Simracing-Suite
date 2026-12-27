// Comando vantare-core: el núcleo sin UI (vantare-core.rs). Lee un simulador o
// reproduce una captura y sirve la foto, los eventos y los derechos.
package main

import (
	"context"
	"fmt"
	"io"
	"os"

	"vantare/core/internal/app"
	"vantare/core/internal/guard"
	"vantare/core/internal/services"
	"vantare/core/internal/services/diagnostics"
)

func main() {
	defer diagnostics.CapturePanic()
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

// run devuelve 2 con argumentos inválidos y 1 si el núcleo falla.
func run(argv []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(argv) > 0 && argv[0] == "--version" {
		fmt.Fprintln(stdout, app.VersionLine(services.Version, services.Channel))
		return 0
	}
	args, err := app.ParseArgs(argv)
	if err != nil {
		fmt.Fprintf(stderr, "%v\n%s\n", err, app.Usage)
		return 2
	}
	fail := func(err error) int {
		fmt.Fprintln(stderr, "vantare-core:", err)
		return 1
	}
	ctx, stop := app.SignalContext(context.Background())
	defer stop()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	product := &app.Product{}
	if args.ManagedRights {
		if product.Nonce, err = app.ReadNonce(stdin); err != nil {
			return fail(err)
		}
	}
	// El lanzador pide el cierre cerrando stdin. La goroutine muere con el
	// proceso: una lectura de consola no se puede interrumpir.
	guard.Go("lector de stdin", func() {
		_, _ = io.Copy(io.Discard, stdin)
		cancel()
	})
	if err := app.Serve(ctx, args, product); err != nil {
		return fail(err)
	}
	return 0
}
