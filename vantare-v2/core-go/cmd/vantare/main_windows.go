// Comando vantare: el lanzador de Vantare. Con --replay o --live antes de «--»
// arranca el núcleo en el propio proceso, sin derechos ni hijos (desarrollo).
package main

import (
	"context"
	"fmt"
	"os"
	"slices"

	"vantare/core/internal/app"
	"vantare/core/internal/supervisor"
)

var (
	version = "0.0.0"
	channel = "development"
)

func main() { os.Exit(run(os.Args[1:])) }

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
	wiring := supervisor.Wiring{Version: version, Channel: channel, StartResident: supervisor.StartResident}
	return wiring.Execute(argv)
}

// development distingue el núcleo suelto de los argumentos del lanzador: los que
// van tras «--» son de los hijos.
func development(argv []string) bool {
	if end := slices.Index(argv, "--"); end >= 0 {
		argv = argv[:end]
	}
	return slices.Contains(argv, "--replay") || slices.Contains(argv, "--live")
}
