// Package workshop: catálogo, solo de lectura, de las escenas empaquetadas.
package workshop

import (
	"cmp"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/hubhost/studio"
)

const (
	fileLimit         = 256
	byteLimit         = 16 * 1024 * 1024
	FrameLimit        = 512
	CaptionLimit      = 160
	CaptionCountLimit = 12
)

// Errores de Snapshot.
var (
	ErrNoDemo  = errors.New("sin escenas")
	ErrInvalid = errors.New("escena no válida")
)

// Scene es una escena de un widget.
type Scene struct {
	ID       string   `json:"id"`
	Label    string   `json:"label"`
	Frames   uint32   `json:"frames"`
	FrameMs  *uint32  `json:"frameMs"`
	WatchFor *string  `json:"watchFor"`
	Captions []string `json:"captions"`
}

// WidgetScenes son las escenas de un widget.
type WidgetScenes struct {
	Kind   studio.WidgetKind `json:"kind"`
	Scenes []Scene           `json:"scenes"`
}

// ValidSceneID: ^[a-z0-9][a-z0-9-]{0,95}$.
func ValidSceneID(id string) bool {
	if id == "" || len(id) > 96 || id[0] == '-' {
		return false
	}
	return !strings.ContainsFunc(id, func(r rune) bool {
		return r != '-' && (r < 'a' || r > 'z') && (r < '0' || r > '9')
	})
}

type sceneFile struct {
	Widget   studio.WidgetKind `json:"widget"`
	Label    string            `json:"label"`
	FrameMs  *uint32           `json:"frameMs"`
	WatchFor *string           `json:"watchFor"`
	Frames   []struct {
		Snapshot json.RawMessage `json:"snapshot"`
		Caption  json.RawMessage `json:"caption"`
	} `json:"frames"`
}

func validText(s string, limit int) bool {
	return !strings.ContainsAny(s, "\x00\r\n") && utf8.RuneCountInString(s) <= limit
}

// captions son todos los rótulos o ninguno.
func (f *sceneFile) captions() []string {
	out := []string{}
	if len(f.Frames) > CaptionCountLimit {
		return out
	}
	for _, frame := range f.Frames {
		var s string
		if json.Unmarshal(frame.Caption, &s) != nil || strings.TrimSpace(s) == "" || strings.Contains(s, "\t") || !validText(s, CaptionLimit) {
			return []string{}
		}
		out = append(out, s)
	}
	return out
}

func parseScene(data []byte) (*sceneFile, bool) {
	var f sceneFile
	if !utf8.Valid(data) || json.Unmarshal(data, &f) != nil || f.Widget == "" || len(f.Frames) == 0 || len(f.Frames) > FrameLimit ||
		!validText(f.Label, 120) || (f.WatchFor != nil && !validText(*f.WatchFor, 400)) {
		return nil, false
	}
	return &f, true
}

func fixtureName(name string) (id string, scene, ok bool) {
	id, scene = strings.CutSuffix(name, ".scene.json")
	if !scene {
		if id, ok = strings.CutSuffix(name, ".snapshot.json"); !ok {
			return "", false, false
		}
	}
	return id, scene, ValidSceneID(id)
}

// Una foto suelta no dice su widget: manda el prefijo más largo.
func snapshotWidget(id string) studio.WidgetKind {
	var best studio.WidgetKind
	for _, k := range studio.AllKinds {
		if (id == string(k) || strings.HasPrefix(id, string(k)+"-")) && len(k) > len(best) {
			best = k
		}
	}
	return best
}

func link(info fs.FileInfo) bool { return info.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0 }

func regularDir(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.IsDir() && !link(info)
}

// openFixture es variable para probar un cambio justo al abrir.
var openFixture = os.Open

// readFixture no sigue enlaces ni sale de la raíz.
func readFixture(root, name string) ([]byte, bool) {
	if !regularDir(root) || filepath.Base(name) != name {
		return nil, false
	}
	path := filepath.Join(root, name)
	before, err := os.Lstat(path)
	if err != nil || !before.Mode().IsRegular() || before.Size() > byteLimit {
		return nil, false
	}
	file, err := openFixture(path)
	if err != nil {
		return nil, false
	}
	defer file.Close()
	if now, err := file.Stat(); err != nil || !os.SameFile(before, now) {
		return nil, false
	}
	data, err := io.ReadAll(io.LimitReader(file, byteLimit+1))
	return data, err == nil && len(data) <= byteLimit
}

type entry struct {
	widget studio.WidgetKind
	scene  Scene
	file   string
	whole  bool // archivo .scene.json
}

// Scenes es el catálogo cargado. valid es vantare_ipc::snapshot_from_saved_json.
type Scenes struct {
	root    string
	entries []entry
	valid   func([]byte) bool
}

// Load lee la carpeta; una raíz ausente o enlazada da un catálogo vacío.
func Load(root string, valid func([]byte) bool) *Scenes {
	s := &Scenes{valid: valid}
	if root == "" || !regularDir(root) {
		return s
	}
	files, err := os.ReadDir(root)
	if err != nil {
		return s
	}
	s.root = root
	var names []string
	for _, f := range files {
		if _, _, ok := fixtureName(f.Name()); ok {
			names = append(names, f.Name())
		}
	}
	slices.Sort(names)
	for _, name := range names[:min(len(names), fileLimit)] {
		e, ok := s.load(name)
		if ok && !slices.ContainsFunc(s.entries, func(p entry) bool { return p.widget == e.widget && p.scene.ID == e.scene.ID }) {
			s.entries = append(s.entries, e)
		}
	}
	slices.SortStableFunc(s.entries, func(a, b entry) int { return cmp.Compare(a.scene.ID, b.scene.ID) })
	return s
}

func (s *Scenes) load(name string) (entry, bool) {
	id, whole, _ := fixtureName(name)
	data, ok := readFixture(s.root, name)
	if !ok {
		return entry{}, false
	}
	e := entry{file: name, whole: whole, scene: Scene{ID: id, Captions: []string{}}}
	if !whole {
		e.widget = snapshotWidget(id)
		if e.widget == "" || !s.valid(data) {
			return entry{}, false
		}
		e.scene.Label, e.scene.Frames = e.widget.Info(nil).Name, 1
		return e, true
	}
	f, ok := parseScene(data)
	if !ok || slices.ContainsFunc(f.Frames, func(frame struct {
		Snapshot json.RawMessage `json:"snapshot"`
		Caption  json.RawMessage `json:"caption"`
	}) bool {
		return !s.valid(frame.Snapshot)
	}) {
		return entry{}, false
	}
	e.widget = f.Widget
	e.scene.Label, e.scene.Frames = f.Label, uint32(len(f.Frames))
	e.scene.FrameMs, e.scene.WatchFor, e.scene.Captions = f.FrameMs, f.WatchFor, f.captions()
	return e, true
}

// Widgets son todos los widgets con sus escenas.
func (s *Scenes) Widgets() []WidgetScenes {
	out := make([]WidgetScenes, 0, len(studio.AllKinds))
	for _, k := range studio.AllKinds {
		scenes := []Scene{}
		for _, e := range s.entries {
			if e.widget == k {
				scenes = append(scenes, e.scene)
			}
		}
		out = append(out, WidgetScenes{k, scenes})
	}
	return out
}

// Snapshot relee la foto de un cuadro de una escena.
func (s *Scenes) Snapshot(widget studio.WidgetKind, id string, frame uint32) ([]byte, error) {
	if s.root == "" {
		return nil, ErrNoDemo
	}
	i := slices.IndexFunc(s.entries, func(e entry) bool { return e.widget == widget && e.scene.ID == id && frame < e.scene.Frames })
	if i < 0 {
		return nil, ErrInvalid
	}
	data, ok := readFixture(s.root, s.entries[i].file)
	if !ok {
		return nil, ErrInvalid
	}
	if s.entries[i].whole {
		f, ok := parseScene(data)
		if !ok || f.Widget != widget || int(frame) >= len(f.Frames) {
			return nil, ErrInvalid
		}
		data = f.Frames[frame].Snapshot
	}
	if !s.valid(data) {
		return nil, ErrInvalid
	}
	return data, nil
}

type catalogReply struct {
	Widgets []WidgetScenes `json:"widgets"`
}

// Module atiende workshop.catalog. Root es la carpeta "fixtures" junto al ejecutable.
type Module struct {
	Root   string
	Valid  func([]byte) bool
	scenes *Scenes
}

// Scenes carga el catálogo la primera vez.
func (m *Module) Scenes() *Scenes {
	if m.scenes == nil {
		m.scenes = Load(m.Root, m.Valid)
	}
	return m.scenes
}

func (*Module) Methods() []string { return []string{"workshop.catalog"} }
func (*Module) Topics() []string  { return nil }

func (m *Module) Request(_ module.Host, _ uint32, _ string, params json.RawMessage) (any, error) {
	if err := module.Decode(params, &struct{}{}, "method"); err != nil {
		return nil, err
	}
	return catalogReply{m.Scenes().Widgets()}, nil
}
