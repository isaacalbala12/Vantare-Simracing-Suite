package settings

// El documento agregado del Hub: migración desde los tres antiguos y
// publicación con comparación de bytes (CAS).

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/ipc"
	"vantare/core/internal/jsonx"
)

const storeLimit = 32 * 1024

// Los documentos antiguos.
const (
	legacyGeneral    = "general"
	legacyAppearance = "appearance"
	legacyZoom       = "zoom"
)

var legacyFiles = map[string]struct {
	name  string
	limit int64
}{
	legacyGeneral:    {"general.json", 4096},
	legacyAppearance: {"appearance.json", 16 * 1024},
	legacyZoom:       {"hub-zoom.json", 128},
}

type document struct {
	version    uint32
	general    Preferences
	appearance Appearance
	zoom       uint16
	// migrationPending: secciones que no se pudieron migrar y quedan protegidas.
	migrationPending []string
	// Campos de un build más nuevo: se conservan al guardar y no cuentan.
	unknown unknown
}

type unknown struct{ root, general, appearance map[string]json.RawMessage }

func defaultDocument() document {
	return document{version: 2, general: defaultPreferences(), appearance: defaultAppearance(), zoom: defaultZoom}
}

func keysOf(v any) []string {
	t := reflect.TypeOf(v)
	keys := make([]string, t.NumField())
	for i := range keys {
		keys[i], _, _ = strings.Cut(t.Field(i).Tag.Get("json"), ",")
	}
	return keys
}

var rootKeys = []string{"version", "general", "appearance", "zoom", "migrationPending"}

// drain saca de object las claves que no se conocen, ordenadas en profundidad.
func drain(object map[string]json.RawMessage, known []string) map[string]json.RawMessage {
	out := map[string]json.RawMessage{}
	for key, value := range object {
		if slices.Contains(known, key) {
			continue
		}
		delete(object, key)
		var tree any
		d := json.NewDecoder(bytes.NewReader(value))
		d.UseNumber()
		if d.Decode(&tree) == nil {
			if sorted, err := jsonx.Marshal(tree); err == nil {
				value = sorted
			}
		}
		out[key] = value
	}
	return out
}

func object(raw []byte) (map[string]json.RawMessage, bool) {
	var fields map[string]json.RawMessage
	err := json.Unmarshal(raw, &fields)
	return fields, err == nil && fields != nil
}

func validZoom(raw json.RawMessage) (uint16, bool) {
	var zoom uint16
	if json.Unmarshal(raw, &zoom) != nil || !slices.Contains(zoomLevels, zoom) {
		return defaultZoom, false
	}
	return zoom, true
}

// parseDocument lee hub-settings.json. badZoom: se usará 100 y se guardará copia.
func parseDocument(data []byte) (d document, badZoom bool, err error) {
	invalid := func(what string) (document, bool, error) {
		return document{}, false, fmt.Errorf("%w: %s", module.ErrFileInvalid, what)
	}
	fields, ok := object(data)
	if !ok {
		return invalid("JSON")
	}
	var version uint64
	if raw, present := fields["version"]; !present || json.Unmarshal(raw, &version) != nil {
		if present {
			return invalid("versión")
		}
		return invalid("falta version")
	} else if version != 2 && version != 3 {
		return document{}, false, futureVersion(raw, 3)
	}
	zoom, goodZoom := validZoom(fields["zoom"])
	d = document{version: uint32(version), zoom: zoom}
	d.unknown.root = drain(fields, rootKeys)
	general, ok := object(fields["general"])
	if !ok {
		return invalid("general")
	}
	d.unknown.general = drain(general, keysOf(Preferences{}))
	rest, err := json.Marshal(general)
	if err != nil {
		return invalid("general")
	}
	if d.general, err = parsePreferences(rest); err != nil {
		return document{}, false, err
	}
	appearance, ok := object(fields["appearance"])
	if !ok {
		return invalid("appearance")
	}
	d.unknown.appearance = drain(appearance, keysOf(Appearance{}))
	if d.appearance, err = parseAppearance(appearance); err != nil {
		return document{}, false, err
	}
	if raw, present := fields["migrationPending"]; present {
		if string(raw) == "null" || json.Unmarshal(raw, &d.migrationPending) != nil ||
			slices.ContainsFunc(d.migrationPending, func(s string) bool { _, known := legacyFiles[s]; return !known }) {
			return invalid("migrationPending")
		}
	}
	if d.version == 2 && len(d.migrationPending) > 0 {
		return invalid("Documento de ajustes no válido")
	}
	d.appearance.clamp()
	return d, !goodZoom, nil
}

// encode conserva el orden de los campos conocidos; los desconocidos van detrás.
func (d document) encode() ([]byte, error) {
	merged := func(known any, extra map[string]json.RawMessage) (json.RawMessage, error) {
		out, err := jsonx.Marshal(known)
		if err != nil || len(extra) == 0 {
			return out, err
		}
		rest, err := jsonx.Marshal(extra)
		if err != nil {
			return nil, err
		}
		if len(out) == 2 {
			return rest, nil
		}
		return append(append(out[:len(out)-1], ','), rest[1:]...), nil
	}
	general, err := merged(d.general, d.unknown.general)
	if err != nil {
		return nil, err
	}
	appearance, err := merged(d.appearance, d.unknown.appearance)
	if err != nil {
		return nil, err
	}
	compact, err := merged(struct {
		Version          uint32          `json:"version"`
		General          json.RawMessage `json:"general"`
		Appearance       json.RawMessage `json:"appearance"`
		Zoom             uint16          `json:"zoom"`
		MigrationPending []string        `json:"migrationPending,omitempty"`
	}{d.version, general, appearance, d.zoom, d.migrationPending}, d.unknown.root)
	if err != nil {
		return nil, err
	}
	var pretty bytes.Buffer
	if err := json.Indent(&pretty, compact, "", "  "); err != nil {
		return nil, err
	}
	return pretty.Bytes(), nil
}

type change struct{ base, desired document }

type store struct {
	files                  module.Files
	root                   string
	value                  document
	warning, mirrorWarning string
	observed               []byte
	protected              bool
	mirrorObserved         []byte
	mirrorProtected        string
	repairZoom             bool
	pending                *change
}

func (s *store) path() string   { return filepath.Join(s.root, ipc.HubSettingsFile) }
func (s *store) mirror() string { return filepath.Join(s.root, "appearance.json") }

func loadStore(files module.Files, root string, layoutPreexisted bool) store {
	// Solo la ausencia confirmada migra: lo que no se puede mirar se protege.
	if _, err := os.Lstat(filepath.Join(root, ipc.HubSettingsFile)); !errors.Is(err, fs.ErrNotExist) {
		return openCurrent(files, root)
	}
	s := store{files: files, root: root, value: defaultDocument()}
	var warnings []string
	for _, kind := range []string{legacyGeneral, legacyAppearance, legacyZoom} {
		source := legacyFiles[kind]
		var apply func(*document)
		observed, warning := files.Open(filepath.Join(root, source.name), source.limit, func(data []byte) (err error) {
			apply, err = parseLegacy(kind, data)
			return err
		})
		if kind == legacyAppearance {
			s.mirrorObserved = observed
		}
		s.protected = s.protected || warning != "" && observed == nil
		if warning != "" {
			warnings = append(warnings, warning)
			if observed != nil {
				apply = emptyLegacy(kind)
			} else {
				apply = nil
			}
		}
		if apply != nil {
			apply(&s.value)
		} else if kind == legacyGeneral {
			s.value.general.OnboardingCompleted = layoutPreexisted
		}
	}
	if !s.protected {
		if err := s.commit(s.value); err != nil {
			if errors.Is(err, module.ErrFileConflict) {
				return openCurrent(files, root)
			}
			warnings = append(warnings, err.Error())
		}
	}
	s.warning = strings.Join(warnings, "; ")
	return s
}

// emptyLegacy es lo que vale un documento antiguo dañado y ya archivado.
func emptyLegacy(kind string) func(*document) {
	if kind == legacyGeneral {
		return func(d *document) { d.general = defaultPreferences(); d.general.Toasts = false }
	}
	return func(*document) {}
}

func parseLegacy(kind string, data []byte) (func(*document), error) {
	switch kind {
	case legacyGeneral:
		fields, ok := object(data)
		if !ok {
			return nil, fmt.Errorf("%w: general.json", module.ErrFileInvalid)
		}
		for _, retired := range []string{"startup", "onboarding_simulators", "onboarding_automatic"} {
			delete(fields, retired)
		}
		rest, err := json.Marshal(fields)
		if err != nil {
			return nil, err
		}
		general, err := parsePreferences(rest)
		return func(d *document) { d.general = general }, err
	case legacyAppearance:
		appearance, err := readStoredAppearance(data)
		return func(d *document) { d.appearance = appearance }, err
	}
	zoom, ok := validZoom(data)
	if !ok {
		return nil, fmt.Errorf("%w: Tamaño de interfaz no válido", module.ErrFileInvalid)
	}
	return func(d *document) { d.zoom = zoom }, nil
}

func openCurrent(files module.Files, root string) store {
	s := store{files: files, root: root}
	value, bad := defaultDocument(), false
	observed, warning := files.Open(s.path(), storeLimit, func(data []byte) error {
		d, badZoom, err := parseDocument(data)
		if err == nil {
			value, bad = d, badZoom
		}
		return err
	})
	mirrorObserved, mirrorWarning := files.Open(s.mirror(), 16*1024, func(data []byte) error {
		_, err := readStoredAppearance(data)
		return err
	})
	s.value, s.observed, s.mirrorObserved = value, observed, mirrorObserved
	s.protected = warning != "" && observed == nil
	if mirrorWarning != "" && mirrorObserved == nil {
		s.mirrorProtected = mirrorWarning
	}
	s.warning = warning
	if s.warning == "" {
		s.warning = mirrorWarning
	}
	s.repairZoom = bad && !s.protected
	if s.repairZoom {
		s.warning = s.path() + ": zoom inválido; se usa 100. Se conservará copia .bak al guardar."
	}
	return s
}

func (s *store) commit(value document) error {
	if s.protected {
		return fmt.Errorf("%w: %s protegido: %s", module.ErrFileUnsupported, s.path(), s.warning)
	}
	data, err := value.encode()
	if err != nil {
		return fmt.Errorf("%w: %v", module.ErrFileInvalid, err)
	}
	err = s.files.Save(s.path(), data, s.observed, module.SaveOptions{Limit: storeLimit, Backup: s.repairZoom})
	if err != nil {
		if errors.Is(err, module.ErrFileConflict) {
			previous := s.value
			current := openCurrent(s.files, s.root)
			current.pending = &change{previous, value}
			if s.mirrorProtected != "" {
				current.mirrorProtected = s.mirrorProtected
			}
			*s = current
		}
		return err
	}
	s.warning, s.repairZoom, s.pending = "", false, nil
	s.value, s.observed = value, data
	return nil
}

var errSectionPending = errors.New("sección pendiente de migración; protegida")

func (s *store) ensureSection(section string) error {
	if slices.Contains(s.value.migrationPending, section) {
		return errSectionPending
	}
	return nil
}

func (s *store) revision() string { return contentHash(s.observed) }

func contentHash(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }

func (s *store) hasWarning() bool {
	return s.warning != "" || s.mirrorWarning != "" || s.mirrorProtected != ""
}

// retry reaplica sobre lo que ganó solo las claves que se habían cambiado.
func (s *store) retry() error {
	if s.pending == nil {
		return nil
	}
	base, desired := s.pending.base, s.pending.desired
	switch {
	case base.appearance != desired.appearance:
		return s.saveAppearance(rebase(base.appearance, desired.appearance, s.value.appearance))
	case base.general != desired.general:
		return s.saveGeneral(rebase(base.general, desired.general, s.value.general))
	}
	zoom := s.value.zoom
	if base.zoom != desired.zoom {
		zoom = desired.zoom
	}
	return s.saveZoom(zoom)
}

// rebase toma de desired los campos que difieren de base.
func rebase[T any](base, desired, current T) T {
	out := current
	b, d, o := reflect.ValueOf(base), reflect.ValueOf(desired), reflect.ValueOf(&out).Elem()
	for i := range b.NumField() {
		if !b.Field(i).Equal(d.Field(i)) {
			o.Field(i).Set(d.Field(i))
		}
	}
	return out
}

func (s *store) saveGeneral(general Preferences) error {
	if err := s.ensureSection(legacyGeneral); err != nil {
		return err
	}
	next := s.value
	next.general = general
	return s.commit(next)
}

func (s *store) saveZoom(zoom uint16) error {
	if err := s.ensureSection(legacyZoom); err != nil {
		return err
	}
	if !slices.Contains(zoomLevels, zoom) {
		return fmt.Errorf("%w: Tamaño de interfaz no válido", module.ErrFileInvalid)
	}
	next := s.value
	next.zoom = zoom
	return s.commit(next)
}

func (s *store) saveAppearance(appearance Appearance) error {
	if err := s.ensureSection(legacyAppearance); err != nil {
		return err
	}
	appearance.clamp()
	next := s.value
	next.appearance = appearance
	if err := s.commit(next); err != nil {
		return err
	}
	// TODO(#1869): retirar el espejo cuando la disposición versione la apariencia.
	err := s.writeMirror(appearance)
	s.mirrorWarning = ""
	if err != nil {
		s.mirrorWarning = fmt.Sprintf("Ajustes guardados en %s; no se pudo actualizar el espejo %s: %v", s.path(), s.mirror(), err)
		fmt.Fprintln(os.Stderr, s.mirrorWarning)
	}
	return nil
}

func (s *store) writeMirror(appearance Appearance) error {
	if s.mirrorProtected != "" {
		return fmt.Errorf("%w: espejo protegido: %s", module.ErrFileUnsupported, s.mirrorProtected)
	}
	compact, err := jsonx.Marshal(struct {
		PaletteVersion uint8 `json:"paletteVersion"`
		Appearance
	}{1, appearance})
	if err != nil {
		return err
	}
	var pretty bytes.Buffer
	if err := json.Indent(&pretty, compact, "", "  "); err != nil {
		return err
	}
	if err := s.files.Save(s.mirror(), pretty.Bytes(), s.mirrorObserved, module.SaveOptions{Limit: 16 * 1024}); err != nil {
		return err
	}
	s.mirrorObserved = pretty.Bytes()
	return nil
}
