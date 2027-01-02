package engineer

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"time"

	"vantare/core/internal/guard"
	"vantare/core/internal/ipc"
	"vantare/core/internal/ipc/files"
)

// El buzón de «Probar la voz» y «Oír» es engineer-request.json: {id, intent}.
// El Ingeniero lo retira al leerlo y contesta en el estado.
const (
	requestLimit = 4 * 1024
	requestAge   = 5 * time.Second // más vieja, ya no la está esperando nadie
)

type request struct {
	ID     string `json:"id"`
	Intent string `json:"intent"`
	at     time.Time
}

// claimRequest retira la petición que haya. Renombrar antes de leer hace que una
// nueva, escrita mientras tanto, no se borre sin mirarla.
func claimRequest(path string) (request, bool, error) {
	var r request
	taken := path + ".taken"
	if err := os.Rename(path, taken); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			err = nil
		}
		return r, false, err
	}
	defer os.Remove(taken)
	info, err := os.Lstat(taken)
	if err != nil {
		return r, false, err
	}
	data, err := files.Read(taken, requestLimit)
	if err != nil {
		return r, false, err
	}
	if err := json.Unmarshal(data, &r); err != nil {
		return r, false, fmt.Errorf("petición ilegible: %w", err)
	}
	if r.ID == "" || len(r.ID) > 64 {
		return r, false, errors.New("petición sin identificador válido")
	}
	r.at = info.ModTime()
	return r, true, nil
}

// watchRequests mira el buzón en su goroutine: la vuelta de la radio no toca el
// disco para esto.
func watchRequests(path string, every time.Duration) (<-chan request, func()) {
	found, stop, done := make(chan request, 1), make(chan struct{}), make(chan struct{})
	guard.Go("buzón del Ingeniero", func() {
		defer close(done)
		ticker := time.NewTicker(every)
		defer ticker.Stop()
		failure := ""
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
			}
			r, ok, err := claimRequest(path)
			message := ""
			if err != nil {
				message = err.Error()
				if message != failure {
					fmt.Fprintf(os.Stderr, "buzón Engineer: %s\n", message)
				}
			}
			failure = message
			if !ok {
				continue
			}
			select {
			case <-found: // manda la última
			default:
			}
			found <- r
		}
	})
	return found, func() {
		close(stop)
		select {
		case <-done:
		case <-time.After(time.Second):
		}
	}
}

// previewable es lo que se puede pedir por el buzón.
var previewable = append(slices.Clone(Intents), RadioCheck)

// Preview toca un aviso fuera de pista, por el mismo camino y volumen, o dice
// por qué no. No queda en el historial ni corta un aviso de verdad.
func (r *Radio) Preview(intent string, now time.Duration) ipc.PreviewResult {
	i := slices.IndexFunc(previewable, func(i Intent) bool { return i.Key() == intent })
	switch {
	case i < 0:
		return ipc.PreviewUnknown
	case !r.settings.Enabled:
		return ipc.PreviewDisabled
	// Sin el juego en marcha, la tecla no puede devolverle la voz: probar, suena.
	case r.muted && r.connection == ipc.EngineerConnectionLive:
		return ipc.PreviewMuted
	case r.settings.Volume == 0:
		return ipc.PreviewNoVolume
	case r.activeDelivery != 0 || previewable[i] == RadioCheck && r.race.blocks(now):
		return ipc.PreviewBusy
	}
	// «Oír» toca la variante que venga, sin gastarla.
	var variant uint8
	if r.locale == LocaleEs {
		variant, _ = r.pick(previewable[i], r.clipsConfigured)
	}
	played, err := r.voice.play(r.locale, previewable[i], variant, r.settings.Volume, r.settings.RadioEffect, now)
	switch {
	case err != nil && errorKind(err) != "NotFound":
		fmt.Fprintf(os.Stderr, "prueba de voz Engineer: %v\n", err)
		return ipc.PreviewFailed
	case err != nil || !played:
		return ipc.PreviewMissing
	}
	// La prueba de radio rota: cada vez, otra grabación.
	if previewable[i] == RadioCheck {
		r.decks.spend(RadioCheck, variant)
	}
	return ipc.PreviewPlayed
}
