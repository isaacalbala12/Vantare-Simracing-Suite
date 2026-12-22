package testing

// Importación única de los dos borradores locales del Hub antiguo. Los bytes
// originales sobreviven.

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"vantare/core/internal/hubhost/strict"
	"vantare/core/internal/ipc"
	"vantare/core/internal/ipc/files"
)

const (
	editorLimit = 512 * 1024
	localLimit  = 16 * 1024

	legacyNone            = "none"
	legacyImported        = "imported"
	legacyImportedTrimmed = "importedTrimmed"
	legacyArchived        = "archived"
	legacyPreserved       = "preserved"

	warnInvalid = "Borrador antiguo inválido o no legible; se conserva el archivo"
	warnChanged = "El borrador antiguo cambió; se conserva el archivo"
	warnArchive = "No se pudo archivar el borrador antiguo; se conserva el archivo"
)

var legacyModules = map[string]string{
	"hub": "hub", "launcher": "launcher", "studio": "overlay_studio", "calendar": "calendar",
	"strategy": "strategy", "engineer": "engineer", "analysis": "telemetry_analysis",
	"testing_center": "testing_center", "workshop": "unknown", "notifications": "unknown",
}

type source struct {
	path     string
	data     []byte
	modified time.Time
	fields   ipc.ReportFields
	trimmed  bool
}

func cleanField(text string, limit int) string {
	text = strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\t':
			return r
		case r >= 0x202a && r <= 0x202e, r == 0x061c, r >= 0x200b && r <= 0x200f,
			r >= 0x2060 && r <= 0x2064, r >= 0x2066 && r <= 0x2069, r == 0xfeff:
			return -1
		case unicode.IsControl(r):
			return ' '
		}
		return r
	}, text)
	end := min(len(text), limit)
	for end < len(text) && !utf8.RuneStart(text[end]) {
		end--
	}
	return text[:end]
}

// readSource devuelve nil, "" si no hay borrador y un aviso si no sirve.
func readSource(path string, editor bool) (*source, string) {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil, ""
	}
	if err != nil || !info.Mode().IsRegular() {
		return nil, warnInvalid
	}
	limit := uint64(localLimit)
	if editor {
		limit = editorLimit
	}
	data, err := files.Read(path, limit)
	if err != nil {
		return nil, warnInvalid
	}
	var fields ipc.ReportFields
	if editor {
		var doc struct {
			Version uint32           `json:"version"`
			Fields  ipc.ReportFields `json:"fields"`
		}
		if strict.Unmarshal(data, &doc) != nil || doc.Version != 1 {
			return nil, warnInvalid
		}
		fields = doc.Fields
	} else {
		var doc struct {
			SchemaVersion uint32    `json:"schemaVersion"`
			Module        string    `json:"module"`
			Fields        [4]string `json:"fields"`
		}
		if strict.Unmarshal(data, &doc) != nil || doc.SchemaVersion != 1 || legacyModules[doc.Module] == "" {
			return nil, warnInvalid
		}
		fields = ipc.ReportFields{ActionText: doc.Fields[0], ExpectedText: doc.Fields[1], ObservedText: doc.Fields[2],
			ContextText: doc.Fields[3], Module: legacyModules[doc.Module]}
	}
	original := fields
	for i, text := range []*string{&fields.ActionText, &fields.ExpectedText, &fields.ObservedText, &fields.ContextText} {
		*text = cleanField(*text, FieldLimits[i])
	}
	if !ValidFields(fields) {
		return nil, warnInvalid
	}
	after, err := os.Lstat(path)
	if err != nil || !after.Mode().IsRegular() || !after.ModTime().Equal(info.ModTime()) || after.Size() != int64(len(data)) {
		return nil, warnChanged
	}
	return &source{path, data, info.ModTime(), fields, fields != original}, ""
}

func (s *source) archivePath() string {
	return strings.TrimSuffix(s.path, filepath.Ext(s.path)) + ".json.imported"
}

func sameBytes(path string, want []byte) bool {
	got, err := files.Read(path, uint64(len(want)))
	return err == nil && bytes.Equal(got, want)
}

func (s *source) unchanged() bool {
	info, err := os.Lstat(s.path)
	return err == nil && info.Mode().IsRegular() && info.ModTime().Equal(s.modified) && sameBytes(s.path, s.data)
}

func (s *source) archived() bool {
	info, err := os.Lstat(s.archivePath())
	return err == nil && info.Mode().IsRegular() && sameBytes(s.archivePath(), s.data)
}

type legacy struct {
	base      string
	sources   []*source
	selected  int
	warning   string
	importing bool
	scanned   bool
	surfaced  bool
	// waitLoad: tras fallar el archivado solo se reintenta al volver a cargar.
	waitLoad bool
	state    string
}

func newLegacy(data string) legacy {
	return legacy{base: filepath.Join(data, "testing-center"), state: legacyNone}
}

func (l *legacy) begin(method string) {
	l.importing = false
	if method != "draft.load" || l.scanned {
		return
	}
	l.scanned = true
	for _, file := range []struct {
		name   string
		editor bool
	}{{"editor-draft.json", true}, {"report-draft.json", false}} {
		s, warning := readSource(filepath.Join(l.base, file.name), file.editor)
		if s != nil {
			l.sources = append(l.sources, s)
		}
		if warning != "" {
			l.warning = warning
		}
	}
	if len(l.sources) > 0 || l.warning != "" {
		l.state = legacyPreserved
	}
	l.selected = 0
	if len(l.sources) == 2 && l.sources[1].modified.After(l.sources[0].modified) {
		l.selected = 1
	}
}

func (l *legacy) archive() string {
	for _, s := range l.sources {
		if !s.unchanged() {
			return warnChanged
		}
		if _, err := os.Lstat(s.archivePath()); !os.IsNotExist(err) && !s.archived() {
			return warnArchive
		}
	}
	// El elegido se retira el último: un archivado interrumpido se recupera.
	order := make([]*source, 0, len(l.sources))
	for i, s := range l.sources {
		if i != l.selected {
			order = append(order, s)
		}
	}
	for _, s := range append(order, l.sources[l.selected]) {
		if _, err := os.Stat(s.archivePath()); err != nil {
			if os.Link(s.path, s.archivePath()) != nil {
				return warnArchive
			}
		}
		if !s.archived() || !s.unchanged() {
			return warnChanged
		}
		if os.Remove(s.path) != nil {
			return warnArchive
		}
	}
	return ""
}

// complete sigue la importación. next es la orden que falta antes de contestar.
func (l *legacy) complete(method string, reply *ipc.ServicesReply) (next *ipc.ReportFields, err error) {
	if method != "draft.load" && method != "draft.save" && method != "draft.discard" {
		return nil, nil
	}
	if reply.Result == ipc.ServicesReplyDraftConflict {
		l.importing = false
	}
	if reply.Result != ipc.ServicesReplyDraft {
		return nil, nil
	}
	draft := reply.Draft
	if method == "draft.load" && draft == nil && !l.importing && l.selected < len(l.sources) {
		l.importing = true
		return &l.sources[l.selected].fields, nil
	}
	if l.importing && (draft == nil || l.selected >= len(l.sources) || draft.Fields != l.sources[l.selected].fields) {
		l.importing = false
		return nil, errRejected
	}
	imported := l.importing
	l.importing = false
	if method == "draft.load" && draft != nil {
		l.surfaced = true
	}
	if l.surfaced && (!l.waitLoad || method == "draft.load") && len(l.sources) > 0 &&
		(draft != nil || method == "draft.discard") {
		if warning := l.archive(); warning != "" {
			l.waitLoad, l.warning = true, warning
		} else {
			l.waitLoad = false
			if l.warning == warnChanged || l.warning == warnArchive {
				l.warning = ""
			}
			l.state = legacyArchived
			if imported {
				l.state = legacyImported
				if l.sources[l.selected].trimmed {
					l.state = legacyImportedTrimmed
				}
			}
			l.sources = nil
			reply.Message += " · borradores antiguos archivados; prevalece el protegido"
		}
	}
	if l.warning != "" {
		l.state = legacyPreserved
		reply.Message += " · " + l.warning
	}
	return nil, nil
}
