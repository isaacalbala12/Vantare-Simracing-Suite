//go:build windows && hubdev

package main

import (
	"io/fs"
	"os"
	"path/filepath"

	"vantare/core/internal/hubhost/install"
)

// developmentUI usa VANTARE_HUB_UI: un ejecutable, o "dev" con el Electron de
// hub-web (desde vantare-v2).
func developmentUI() (string, []string, error) {
	value := os.Getenv("VANTARE_HUB_UI")
	switch value {
	case "":
		return "", nil, fs.ErrNotExist
	case "dev":
		web, err := filepath.Abs("hub-web")
		if err != nil {
			return "", nil, err
		}
		exe, err := install.Canonical(filepath.Join(web, "node_modules/electron/dist/electron.exe"))
		return exe, []string{web}, err
	}
	exe, err := install.Canonical(value)
	return exe, nil, err
}
