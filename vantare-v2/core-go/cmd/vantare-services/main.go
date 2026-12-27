// Comando vantare-services: el proceso auxiliar con la red y los almacenes
// (vantare-services.rs). Lo arranca el supervisor; las órdenes directas son
// --version, --diagnostics, --verify-update y --sign-update.
package main

import (
	"fmt"
	"io"
	"os"

	"vantare/core/internal/services"
	"vantare/core/internal/services/app"
)

func main() { os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr)) }

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) > 0 && args[0] == "--version" {
		channel := services.Channel
		if channel == "" {
			channel = "development"
		}
		fmt.Fprintf(stdout, "Vantare Native %s (%s)\n", services.Version, channel)
		return 0
	}
	if err := app.Run(args, stdin, stdout); err != nil {
		fmt.Fprintln(stderr, "vantare-services:", err)
		return 1
	}
	return 0
}
