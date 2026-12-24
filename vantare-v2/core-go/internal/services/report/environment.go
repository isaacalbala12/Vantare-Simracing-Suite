package report

import (
	"fmt"
	"path/filepath"

	"golang.org/x/sys/windows"

	"vantare/core/internal/services"
	"vantare/core/internal/services/diagnostics"
)

// installation usa un UUID propio: el informe autenticado no revela el de uso.
func installation(root, channel string) (string, error) {
	id, err := diagnostics.AnonymousID(filepath.Join(root, "testing"))
	if err != nil {
		return "", err
	}
	return "Instalación anónima: " + id + "\nCanal de distribución: " + channel, nil
}

// LocalEnvironment describe este equipo.
func LocalEnvironment(channel string) (Environment, error) {
	root, err := diagnostics.DataRoot()
	if err != nil {
		return Environment{}, err
	}
	product := services.Channel
	if product == "" {
		product = "development"
	}
	context, err := installation(root, product)
	if err != nil {
		return Environment{}, err
	}
	v := windows.RtlGetVersion()
	return Environment{
		Channel: RPCChannel(channel), AppVersion: services.Version,
		OSVersion:    fmt.Sprintf("Windows %d.%d.%d", v.MajorVersion, v.MinorVersion, v.BuildNumber),
		Installation: &context,
	}, nil
}
