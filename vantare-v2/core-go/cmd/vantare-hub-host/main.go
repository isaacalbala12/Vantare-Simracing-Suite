//go:build windows

// vantare-hub-host es el puente entre el Hub (Electron) y el núcleo. La
// instalación lo llama bin/vantare-hub.exe.
package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"vantare/core/internal/hubhost"
	"vantare/core/internal/hubhost/install"
	"vantare/core/internal/hubhost/process"
	"vantare/core/internal/ipc/pipe"
	"vantare/core/internal/services"
)

const (
	refusedRecordings = "Hub: no arranca porque la sesión le ha pasado una carpeta de grabaciones que no es la de esta instalación."
	stalledUI         = "Hub: se ha cerrado porque la ventana dejó de responder."
)

func main() {
	channel := services.Channel
	if channel == "" {
		channel = "development"
	}
	if len(os.Args) > 1 && os.Args[1] == "--version" {
		fmt.Printf("Vantare Native %s (%s)\n", services.Version, channel)
		return
	}
	code, err := run(channel)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Hub host failed:", err)
		os.Exit(1)
	}
	os.Exit(int(code))
}

func run(channel string) (uint8, error) {
	executable, err := os.Executable()
	if err != nil {
		return 0, err
	}
	if redirected, err := install.RedirectIfNeeded(executable); redirected || err != nil {
		return 0, err
	}
	generation, installed := install.Generation(executable)
	root := ""
	if installed {
		root = install.Root(generation)
	}
	defaultPipe, err := pipe.DefaultPipeName()
	if err != nil {
		return 0, err
	}
	args, err := hubhost.ParseArgs(os.Args[1:], defaultPipe, root)
	if err != nil {
		if errors.Is(err, hubhost.ErrRecordings) && installed {
			install.LogOnce(root, refusedRecordings)
		}
		return 0, err
	}
	if !hubhost.IsHubImage(executable) {
		return 0, errors.New("prepare the QA host image first")
	}
	var ui string
	var uiArgs []string
	var confirm hubhost.Confirmation
	if installed {
		// Nunca se arranca la interfaz antes de verificar la instalación.
		if ui, err = install.UI(generation); err == nil {
			confirm, err = install.NewReady(root, os.Getenv("VANTARE_BOOT_TOKEN"))
		}
	} else {
		ui, uiArgs, err = developmentUI()
	}
	if err != nil {
		return 0, err
	}
	code, err := hubhost.Run(hubhost.Launch{
		Args: args, UI: ui, UIArgs: uiArgs, ControlClosed: process.ControlClosed,
		Assemble: func() (hubhost.Assembly, error) {
			return assemble(args, filepath.Dir(executable), channel, confirm)
		},
	})
	if errors.Is(err, hubhost.ErrUIStalled) && installed {
		install.LogOnce(root, stalledUI)
	}
	return code, err
}
