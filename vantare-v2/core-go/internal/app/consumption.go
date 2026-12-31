package app

// Consumo por coche y circuito guardado en el equipo: un archivo por
// combinación, con las últimas sesiones. El nombre es un resumen de la clave,
// así que en disco no queda ni el nombre del coche ni el del piloto.

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"path/filepath"
	"slices"
	"sync/atomic"
	"time"

	"vantare/core/internal/domain"
	"vantare/core/internal/guard"
	"vantare/core/internal/ipc/files"
	"vantare/core/internal/livestrategy"
)

const (
	consumptionVersion  = 1
	consumptionLimit    = 64 << 10
	consumptionSessions = 5
	consumptionLaps     = 40 // por sesión
)

type consumptionSession struct {
	ID   int64              `json:"id"`
	Laps []livestrategy.Lap `json:"laps"`
}

type consumptionFile struct {
	Version  int                  `json:"version"`
	Sessions []consumptionSession `json:"sessions"`
}

// consumptionJob pide leer una clave y, con sesión, guardar antes sus vueltas.
type consumptionJob struct {
	key     livestrategy.Key
	session consumptionSession
}

type consumptionRead struct {
	key    livestrategy.Key
	stored livestrategy.Stored
}

// consumption mide y recuerda. El disco solo lo toca su goroutine: la foto
// nunca lo espera.
type consumption struct {
	dir  string
	jobs chan consumptionJob
	read atomic.Pointer[consumptionRead]

	// Desde aquí, solo de la goroutine de las fotos.
	wanted   livestrategy.Key
	recorder livestrategy.Recorder
	epoch    uint64
	session  domain.SessionID
	current  consumptionSession
}

func newConsumption(dir string) *consumption {
	return &consumption{dir: dir, jobs: make(chan consumptionJob, 8)}
}

func watchConsumption(ctx context.Context, dir string) *consumption {
	c := newConsumption(dir)
	guard.Go("consumo guardado", func() {
		for {
			select {
			case job := <-c.jobs:
				c.run(job)
			case <-ctx.Done():
				return
			}
		}
	})
	return c
}

// observe mide la vuelta y devuelve lo guardado del coche y circuito de la
// foto; cero mientras no se sepa o no se haya leído.
func (c *consumption) observe(s *domain.Snapshot) livestrategy.Stored {
	key, ok := livestrategy.KeyOf(s)
	if !ok {
		return livestrategy.Stored{}
	}
	if key != c.wanted || s.Epoch != c.epoch || s.State.Session.ID != c.session {
		select {
		case c.jobs <- consumptionJob{key: key}:
			c.wanted, c.epoch, c.session = key, s.Epoch, s.State.Session.ID
			c.recorder, c.current = livestrategy.Recorder{}, consumptionSession{ID: time.Now().UnixNano()}
		default: // cola llena: en la foto siguiente
			return livestrategy.Stored{}
		}
	}
	if lap, ok := c.recorder.Observe(s); ok {
		c.current.Laps = append(c.current.Laps, lap)
		if over := len(c.current.Laps) - consumptionLaps; over > 0 {
			c.current.Laps = c.current.Laps[over:]
		}
		// Va la sesión entera: si la cola está llena, la lleva la siguiente.
		select {
		case c.jobs <- consumptionJob{key, consumptionSession{c.current.ID, slices.Clone(c.current.Laps)}}:
		default:
		}
	}
	if read := c.read.Load(); read != nil && read.key == key {
		return read.stored
	}
	return livestrategy.Stored{}
}

func (c *consumption) path(key livestrategy.Key) string {
	sum := sha256.Sum256(fmt.Appendf(nil, "%q", []any{key.Simulator, key.Class, key.Vehicle, key.Track, key.LengthM}))
	return filepath.Join(c.dir, fmt.Sprintf("%x.json", sum[:16]))
}

// load lee el archivo. Uno roto es como si no estuviera; write false protege el
// de otra versión o el que ahora no se deja leer.
func (c *consumption) load(path string) (file consumptionFile, write bool) {
	data, err := files.Read(path, consumptionLimit)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return consumptionFile{}, true
	case err != nil && files.KindOf(err) != files.InvalidInput:
		log.Printf("vantare: consumo guardado sin leer: %v", err)
		return consumptionFile{}, false
	case err == nil:
		err = json.Unmarshal(data, &file)
	}
	if err == nil && file.Version != consumptionVersion {
		log.Printf("vantare: consumo guardado de otra versión (%d): se ignora", file.Version)
		return consumptionFile{}, false
	}
	if err != nil {
		log.Printf("vantare: consumo guardado roto, se ignora: %v", err)
		return consumptionFile{}, true
	}
	return file, true
}

func (c *consumption) run(job consumptionJob) {
	path := c.path(job.key)
	file, write := c.load(path)
	if write && len(job.session.Laps) > 0 {
		file.Version = consumptionVersion
		file.Sessions = append(slices.DeleteFunc(file.Sessions, func(s consumptionSession) bool { return s.ID == job.session.ID }), job.session)
		file.Sessions = file.Sessions[max(0, len(file.Sessions)-consumptionSessions):]
		data, err := json.Marshal(file)
		if err == nil {
			err = files.Save(path, data, files.Replace, files.Options{Limit: consumptionLimit})
		}
		if err != nil {
			log.Printf("vantare: consumo sin guardar: %v", err)
		}
	}
	var laps []livestrategy.Lap
	for _, session := range file.Sessions {
		laps = append(laps, session.Laps...)
	}
	c.read.Store(&consumptionRead{job.key, livestrategy.High(laps)})
}
