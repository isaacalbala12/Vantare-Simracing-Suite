package supervisor

import (
	"os"
	"path/filepath"
	"slices"
	"time"
)

// overlaysSettle es lo que los overlays llevan vivos antes de dar la sesión por
// abierta. Agotar sus cinco reintentos pide 7,75 s como poco: el doble cubre un
// fallo al pintar y deja de sobra dentro del minuto que espera el instalador.
var overlaysSettle = 15 * time.Second

// announceOpened publica <raíz>/session-ready, lo que confirma una versión a
// prueba, cuando el Hub ha contestado (hub-ready con su testigo) y los overlays
// llevan overlaysSettle vivos.
func (d *driver) announceOpened(now time.Time) {
	if d.opened || d.machine.stopping {
		return
	}
	hub := slices.IndexFunc(d.services, func(s Service) bool { return s.ReadyRoot != "" })
	overlays := slices.IndexFunc(d.services, func(s Service) bool { return s.Name == "overlays" })
	if hub < 0 || overlays < 0 {
		return
	}
	if c := d.machine.children[overlays]; c.state != alive || now.Sub(c.at) < overlaysSettle {
		return
	}
	root, token := d.services[hub].ReadyRoot, d.services[hub].BootToken
	answered, err := readLimited(filepath.Join(root, "hub-ready"), int64(len(token)))
	if err != nil || string(answered) != token {
		return
	}
	temporary := filepath.Join(root, "session-ready-"+token+".tmp")
	if err := os.WriteFile(temporary, answered, 0o600); err != nil {
		logf("publicar la sesión abierta: %v", err)
		return
	}
	if err := os.Rename(temporary, filepath.Join(root, "session-ready")); err != nil {
		logf("publicar la sesión abierta: %v", err)
		return
	}
	d.opened = true
}
