package ipc

import (
	"errors"
	"os"
	"path/filepath"
)

const HubSettingsFile = "hub-settings.json"
const RecordingsDir = "recordings"

type Root struct{ base string }

func RootFromEnv() (Root, error) {
	base := os.Getenv("VANTARE_NATIVE_DATA_ROOT")
	if base == "" {
		base = os.Getenv("LOCALAPPDATA")
	}
	if base == "" {
		return Root{}, errors.New("directorio base de datos no definido")
	}
	if !filepath.IsAbs(base) {
		return Root{}, errors.New("la raíz de datos debe ser absoluta")
	}
	return Root{base}, nil
}

func (r Root) Base() string     { return r.base }
func (r Root) Native() string   { return filepath.Join(r.base, "Vantare", "native") }
func (r Root) Hub() string      { return filepath.Join(r.base, "VantareNative", "hub") }
func (r Root) Layout() string   { return filepath.Join(r.Native(), "layout.json") }
func (r Root) Engineer() string { return filepath.Join(r.Native(), "engineer.json") }
func (r Root) Launcher() string { return filepath.Join(r.Native(), "launcher.json") }
func (r Root) Services() string { return filepath.Join(r.Native(), "services") }
func (r Root) Rights() string   { return filepath.Join(r.Native(), "rights") }
func (r Root) Logs() string     { return filepath.Join(r.Native(), "logs") }

func replaceExtension(path, extension string) string {
	return path[:len(path)-len(filepath.Ext(path))] + "." + extension
}
