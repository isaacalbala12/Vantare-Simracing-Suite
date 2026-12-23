package diagnostics

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"runtime"
	"strings"
	"time"

	"vantare/core/internal/hubhost/strict"
	"vantare/core/internal/services"
)

const endpoint = "https://eu.i.posthog.com/i/v0/e/"

// flush envía los pendientes con consentimiento vigente y borra lo confirmado.
func flush(ctx context.Context, root string, h *services.Http, target *url.URL, key string) error {
	if strings.TrimSpace(key) == "" {
		return nil
	}
	// Exclusión entre auxiliares; el SO libera el cerrojo si el proceso cae.
	unlock, err := fileLock(root, "posthog-send.lock")
	if err != nil {
		return err
	}
	defer unlock()
	for _, folder := range []string{"crashes", "usage"} {
		for n := range queueLimit {
			if ctx.Err() != nil {
				return nil
			}
			if err := send(root, folder, slot(root, folder, n), h, target, key); err != nil {
				return err
			}
		}
	}
	return nil
}

func allowed(p Privacy, folder string) bool {
	return folder == "crashes" && p.Crashes || folder == "usage" && p.Usage
}

func send(root, folder, path string, h *services.Http, target *url.URL, key string) error {
	data, err := readBounded(path, fileLimit)
	if errors.Is(err, services.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	// Revocar también descarta pendientes; nunca se reactivan.
	p, err := Load(root)
	if err != nil {
		return err
	}
	if !allowed(p, folder) {
		return remove(path)
	}
	var event string
	var properties map[string]any
	var generation uint64
	if folder == "crashes" {
		var c crash
		// Lo parcial o ajeno libera su slot.
		if strict.Unmarshal(data, &c) != nil {
			return remove(path)
		}
		version := "unknown"
		if c.Version == services.Version {
			version = services.Version
		}
		stack := c.Frames[:min(len(c.Frames), 64)]
		if stack == nil {
			stack = []uint64{}
		}
		event, generation = "crash", c.Generation
		properties = map[string]any{"code": "native_panic", "version": version, "os": runtime.GOOS, "stack": stack}
	} else {
		var pending pendingUsage
		if strict.Unmarshal(data, &pending) != nil || !pending.Usage.valid() {
			return remove(path)
		}
		event, generation, properties = pending.Usage.Event, pending.Generation, pending.Usage.properties()
	}
	properties["$process_person_profile"] = false
	properties["$ip"] = nil
	properties["$geoip_disable"] = true
	// El cerrojo se mantiene hasta terminar el POST acotado.
	unlock, err := consentLock(root)
	if err != nil {
		return err
	}
	defer unlock()
	current, err := Load(root)
	if err != nil {
		return err
	}
	if current.Generation != generation || !allowed(current, folder) {
		return remove(path)
	}
	distinct := "native-crash"
	if folder == "usage" {
		if distinct, err = AnonymousID(root); err != nil {
			return err
		}
	}
	response, err := h.PostJSON(target, map[string]any{"api_key": key, "event": event, "distinct_id": distinct, "properties": properties}, "", "")
	if err != nil {
		return err
	}
	if err := response.Success(); err != nil {
		return err
	}
	// La captura de la UE responde "Ok"; la antigua, 1.
	var body struct {
		Status any `json:"status"`
	}
	if err := response.JSON(&body); err != nil {
		return err
	}
	if body.Status != 1.0 && body.Status != "Ok" {
		return services.ErrProtocol
	}
	return remove(path)
}

// Worker envía cada minuto mientras viva services.
type Worker struct {
	cancel context.CancelFunc
	done   chan struct{}
}

// StartWorker devuelve nil sin clave de compilación.
func StartWorker() (*Worker, error) {
	if !Configured() {
		return nil, nil
	}
	root, err := DataRoot()
	if err != nil {
		return nil, err
	}
	target, err := services.ParseURL(endpoint)
	if err != nil {
		return nil, services.ErrUnconfigured
	}
	ctx, cancel := context.WithCancel(context.Background())
	w := &Worker{cancel, make(chan struct{})}
	go func() {
		defer close(w.done)
		// guard importa este paquete: aquí se anota igual y cae solo el emisor.
		defer func() { _ = recover() }()
		defer CapturePanic()
		h := services.NewHTTP()
		defer h.Close()
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			if err := flush(ctx, root, h, target, services.PostHogKey); err != nil {
				fmt.Fprintln(os.Stderr, "diagnóstico:", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	return w, nil
}

// Close detiene el emisor y espera; admite un Worker nil.
func (w *Worker) Close() {
	if w != nil {
		w.cancel()
		<-w.done
	}
}
