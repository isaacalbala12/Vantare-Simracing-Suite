package lmu

import (
	"archive/tar"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"path"
	"slices"
	"strings"
	"time"
)

const (
	corpusSchema     = "vantare.lmu-temporal-high-rate.v1"
	restSchema       = "vantare.lmu-rest-bodies.v1"
	maxFrameBytes    = 1 << 20
	maxRestBytes     = 2*maxResponseBytes + 1024
	maxManifestBytes = 16 << 20
	maxMetadataBytes = 64 << 20
)

func OpenReplay(filename string, override ...string) (*Replay, error) {
	var build *string
	if len(override) > 0 {
		build = &override[0]
	}
	bin := strings.HasSuffix(filename, ".bin")
	full := strings.HasSuffix(filename, ".lmu.gz")
	archive := strings.HasSuffix(filename, ".tar.gz")
	if !bin && !full && !archive {
		return nil, invalid("se esperaba .bin, .tar.gz o .lmu.gz")
	}
	if bin && build == nil {
		return nil, invalid("un fixture .bin necesita --build <versión de LMU>")
	}
	file, err := os.Open(filename)
	if err != nil {
		return nil, err
	}
	var replay *Replay
	switch {
	case bin:
		defer file.Close()
		frame, err := io.ReadAll(io.LimitReader(file, maxFrameBytes+1))
		if err != nil {
			return nil, err
		}
		if len(frame) > maxFrameBytes {
			return nil, invalid("fixture LMU supera 1 MiB")
		}
		return NewReplay(*build, []ReplayEvent{{Kind: ReplayEventShm, Frame: frame}}), nil
	case full:
		replay, err = openFull(file, build)
	default:
		replay, err = openCorpus(file, build)
	}
	if err != nil {
		_ = file.Close()
	}
	return replay, err
}

type replayFiles struct {
	gzip io.Closer
	file *os.File
}

func (f replayFiles) Close() error { return firstError(f.gzip.Close(), f.file.Close()) }

func openFull(file *os.File, build *string) (*Replay, error) {
	reader, err := NewReader(file)
	if err != nil {
		return nil, err
	}
	opened := false
	defer func() {
		if !opened {
			_ = reader.Close()
		}
	}()
	header, err := reader.Next()
	if err != nil {
		return nil, err
	}
	var details struct {
		Schema string
		Build  *string
	}
	if header.Kind != "header" || json.Unmarshal(header.Details, &details) != nil || details.Schema != Schema {
		return nil, invalid("cabecera LMU desconocida")
	}
	if build == nil {
		build = details.Build
	}
	if build == nil {
		return nil, invalid("sin build")
	}
	opened = true
	return newReplay(*build, func() (ReplayEvent, error) {
		record, err := reader.Next()
		if err != nil {
			return ReplayEvent{}, err
		}
		if record.AtNS > math.MaxInt64 || record.StartedNS > math.MaxInt64 {
			return ReplayEvent{}, invalid("instante LMU fuera de rango")
		}
		e := ReplayEvent{At: time.Duration(record.AtNS)}
		switch record.Kind {
		case "shm":
			var details struct{ Stable bool }
			if record.Key == "LMU_Data" && json.Unmarshal(record.Details, &details) == nil && details.Stable {
				if len(record.Body) < objectOutSize {
					return ReplayEvent{}, invalid("LMU_Data demasiado corto")
				}
				e.Kind, e.Frame = ReplayEventShm, record.Body[:objectOutSize]
			} else {
				e.Kind = ReplayEventTick
			}
		case "rest":
			e.Kind, e.Started, e.Path = ReplayEventEndpoint, time.Duration(record.StartedNS), record.Key
			if record.Status != nil && *record.Status == 200 && record.Error == nil {
				e.Body = record.Body
			}
		case "gap":
			e.Kind = ReplayEventTick
			if record.Key == "LMU_Data" {
				e.Kind = ReplayEventDisconnected
			}
		case "footer":
			e.Kind = ReplayEventTick
		default:
			return ReplayEvent{}, invalid("registro LMU desconocido")
		}
		return e, nil
	}, replayFiles{reader, file}), nil
}

type corpusEvent struct {
	AtUTC               string  `json:"atUtc"`
	Kind                string  `json:"kind"`
	Index               *uint64 `json:"index"`
	StandingsStartedUTC string  `json:"standingsStartedUtc"`
	SessionStartedUTC   string  `json:"sessionStartedUtc"`
}

type manifest struct {
	Schema string            `json:"schema"`
	Build  *string           `json:"build"`
	Events []json.RawMessage `json:"events"`
}

type restBodies struct {
	Schema    string          `json:"schema"`
	Standings json.RawMessage `json:"standings"`
	Session   json.RawMessage `json:"sessionInfo"`
}

func openCorpus(file *os.File, build *string) (*Replay, error) {
	gz, err := gzip.NewReader(file)
	if err != nil {
		return nil, err
	}
	opened := false
	defer func() {
		if !opened {
			_ = gz.Close()
		}
	}()
	reader := tar.NewReader(gz)
	var m manifest
	var rests []restBodies
	var first []byte
	var size int
	for first == nil {
		name, body, err := readMember(reader)
		if err == io.EOF {
			return nil, invalid("el corpus no tiene lecturas SHM")
		}
		if err != nil {
			return nil, err
		}
		if name == "manifest.json" || strings.HasPrefix(name, "rest-") {
			size += len(body)
			if size > maxMetadataBytes {
				return nil, invalid("metadatos LMU superan 64 MiB")
			}
		}
		switch {
		case name == "manifest.json":
			if err := json.Unmarshal(body, &m); err != nil {
				return nil, err
			}
		case strings.HasPrefix(name, "rest-"):
			var rest restBodies
			if err := json.Unmarshal(body, &rest); err != nil {
				return nil, err
			}
			if rest.Schema != restSchema {
				return nil, invalid("esquema de ronda REST desconocido")
			}
			rests = append(rests, rest)
		case strings.HasPrefix(name, "shm-"):
			first = body
		}
	}
	if m.Schema != corpusSchema {
		return nil, fmt.Errorf("esquema de corpus desconocido: %s", m.Schema)
	}
	if build == nil {
		build = m.Build
	}
	if build == nil {
		return nil, invalid("falta el campo build")
	}
	if len(m.Events) == 0 {
		return nil, invalid("corpus sin eventos")
	}
	var initial corpusEvent
	if err := json.Unmarshal(m.Events[0], &initial); err != nil {
		return nil, err
	}
	origin, err := parseUTC(initial.AtUTC)
	if err != nil {
		return nil, err
	}
	at := func(value string) (time.Duration, error) {
		stamp, err := parseUTC(value)
		if err != nil {
			return 0, err
		}
		delta := stamp.Sub(origin.Add(-time.Second))
		if delta < 0 {
			return 0, invalid("instante anterior al origen")
		}
		return delta, nil
	}
	opened = true
	// Dos búferes alternos bastan: Replay guarda la última lectura (latest) y
	// como mucho una adelantada. Uno nuevo por lectura daba 20 MB/s de basura.
	var buffers [2][]byte
	var reads int
	return newReplay(*build, func() (ReplayEvent, error) {
		if len(m.Events) == 0 {
			return ReplayEvent{}, io.EOF
		}
		var event corpusEvent
		if err := json.Unmarshal(m.Events[0], &event); err != nil {
			return ReplayEvent{}, err
		}
		m.Events = m.Events[1:]
		now, err := at(event.AtUTC)
		if err != nil {
			return ReplayEvent{}, err
		}
		e := ReplayEvent{At: now}
		switch event.Kind {
		case "shm":
			e.Kind, e.Frame = ReplayEventShm, first
			if first != nil {
				first = nil
				break
			}
			slot := &buffers[reads%2]
			reads++
			_, e.Frame, err = readMember(reader, *slot)
			*slot = e.Frame
			if err == io.EOF {
				err = invalid("faltan lecturas SHM")
			}
		case "rest":
			e.Kind = ReplayEventRest
			if event.Index == nil {
				return ReplayEvent{}, invalid("evento REST sin index")
			}
			index := *event.Index
			if index >= uint64(len(rests)) {
				return ReplayEvent{}, fmt.Errorf("falta la ronda REST %d", index)
			}
			e.Standings, e.Session = rests[index].Standings, rests[index].Session
			if e.Standings == nil {
				e.Standings = []byte("null")
			}
			if e.Session == nil {
				e.Session = []byte("null")
			}
			e.StandingsStarted, err = at(event.StandingsStartedUTC)
			if err == nil {
				e.SessionStarted, err = at(event.SessionStartedUTC)
			}
		default:
			return ReplayEvent{}, fmt.Errorf("evento de corpus desconocido: %s", event.Kind)
		}
		return e, err
	}, replayFiles{gz, file}), nil
}

func parseUTC(value string) (time.Time, error) {
	whole, fraction, ok := strings.Cut(strings.TrimSuffix(value, "Z"), ".")
	if ok && strings.HasSuffix(value, "Z") {
		value = whole + "." + fraction[:min(9, len(fraction))] + "Z"
		if t, err := time.Parse(time.RFC3339Nano, value); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("instante UTC inválido: %s", value)
}

// readMember lee la siguiente entrada, sobre reuse si se da y cabe.
func readMember(reader *tar.Reader, reuse ...[]byte) (string, []byte, error) {
	for {
		h, err := reader.Next()
		if err != nil {
			return "", nil, err
		}
		if h.Typeflag == tar.TypeDir && h.Size == 0 {
			continue
		}
		name := path.Base(h.Name)
		if h.Typeflag != tar.TypeReg && h.Typeflag != tar.TypeRegA {
			return "", nil, fmt.Errorf("entrada tar %#x inesperada en %s", h.Typeflag, h.Name)
		}
		limit := maxResponseBytes
		switch {
		case strings.HasPrefix(name, "shm-"):
			limit = maxFrameBytes
		case name == "manifest.json":
			limit = maxManifestBytes
		case strings.HasPrefix(name, "rest-"):
			limit = maxRestBytes
		}
		if h.Size < 0 || h.Size > int64(limit) {
			return "", nil, fmt.Errorf("miembro LMU demasiado grande: %s", h.Name)
		}
		var body []byte
		if len(reuse) > 0 {
			body = reuse[0][:0]
		}
		body = slices.Grow(body, int(h.Size))[:h.Size]
		_, err = io.ReadFull(reader, body)
		return name, body, err
	}
}
