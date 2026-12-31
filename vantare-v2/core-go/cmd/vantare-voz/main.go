//go:build windows

// vantare-voz junta la voz del Ingeniero para el paquete (build-candidate.ps1):
// vantare-voz CARPETA-DE-CLIPS CARPETA-DE-SALIDA. No se distribuye.
package main

import (
	"fmt"
	"os"

	"vantare/core/internal/engineer"
)

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "uso: vantare-voz CLIPS SALIDA")
		os.Exit(2)
	}
	if err := engineer.PackVoice(os.Args[1], os.Args[2]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
