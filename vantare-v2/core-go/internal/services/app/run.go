package app

import (
	"io"
	"os"
	"strconv"

	"vantare/core/internal/ipc"
	"vantare/core/internal/services"
	"vantare/core/internal/services/bridge"
	"vantare/core/internal/services/config"
	"vantare/core/internal/services/diagnostics"
	"vantare/core/internal/services/host"
	"vantare/core/internal/services/updatemanifest"
)

// Run es el proceso de services: argumentos sin el nombre del programa.
func Run(args []string, stdin io.Reader, stdout io.Writer) error {
	defer diagnostics.CapturePanic()
	if len(args) > 0 && (args[0] == "--verify-update" || args[0] == "--sign-update") {
		return manifest(args, stdin, stdout)
	}
	if len(args) == 1 && args[0] == "--diagnostics" {
		worker, err := diagnostics.StartWorker()
		if err != nil {
			return err
		}
		defer worker.Close()
		// El EOF del supervisor es la cancelación; este modo no abre nada más.
		if _, err := io.Copy(io.Discard, stdin); err != nil {
			return services.ErrProtocol
		}
		return nil
	}
	managed := len(args) > 0 && args[len(args)-1] == "--managed"
	if managed {
		args = args[:len(args)-1]
	}
	if len(args) != 3 && len(args) != 4 {
		return services.ErrProtocol
	}
	pid, err := strconv.ParseUint(args[1], 10, 32)
	if err != nil {
		return services.ErrProtocol
	}
	options := host.Options{Pipe: args[0], ParentPID: uint32(pid), ParentImage: args[2]}
	build := config.Load()
	root := ""
	if len(args) == 4 {
		root = args[3]
	} else if root, err = DefaultRoot(); err != nil {
		return err
	}
	a := New(build, root)
	defer a.Close()
	if c := bridge.FromBuild(build, services.AccountBridgeURL); c != nil {
		if err := a.ConfigureBridge(c); err != nil {
			return err
		}
	}
	if managed {
		core, err := ipc.ControlRead[ipc.CoreLink](stdin)
		if err != nil {
			return services.ErrProtocol
		}
		a.AttachCore(core)
	}
	worker, err := diagnostics.StartWorker()
	if err != nil {
		_, _ = io.WriteString(os.Stderr, "diagnóstico: "+err.Error()+"\n")
	}
	defer worker.Close()
	return host.Serve(options, stdin, stdout, a.Handle)
}

func manifest(args []string, stdin io.Reader, stdout io.Writer) error {
	input, err := io.ReadAll(io.LimitReader(stdin, 65540))
	if err != nil {
		return services.ErrProtocol
	}
	input = updatemanifest.WithoutInitialBOM(input)
	var output []byte
	switch {
	case len(args) == 1 && args[0] == "--verify-update":
		output, err = updatemanifest.Verify(input)
	case len(args) == 2 && args[0] == "--sign-update":
		output, err = updatemanifest.SignFile(input, args[1])
	default:
		err = services.ErrProtocol
	}
	if err != nil {
		return err
	}
	if _, err := stdout.Write(output); err != nil {
		return services.ErrProtocol
	}
	return nil
}
