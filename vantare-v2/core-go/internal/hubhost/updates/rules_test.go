package updates

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type object = map[string]any

var oldID, newID = strings.Repeat("a", 32), strings.Repeat("c", 32)

// installed escribe una generación y devuelve su ejecutable y su referencia.
func installed(t *testing.T, root, id string, edit func(object)) (string, object) {
	t.Helper()
	pkg := filepath.Join(root, "generations", id)
	executable := filepath.Join(pkg, "bin", "vantare-hub.exe")
	write(t, executable, "inert")
	if err := os.MkdirAll(filepath.Join(pkg, "data"), 0o700); err != nil {
		t.Fatal(err)
	}
	m := object{"schema": 1, "product": "vantare-native", "candidate": true, "architecture": "windows-x64",
		"version": "1.2.3", "channel": "testers", "data_schema": "opaque-v1", "source_sha": strings.Repeat("a", 40),
		"source_dirty": false, "build_profile": "Release",
		"files": []object{{"path": "bin/vantare-hub.exe", "size": 5, "sha256": strings.Repeat("b", 64)}}}
	if edit != nil {
		edit(m)
	}
	raw, _ := json.Marshal(m)
	write(t, filepath.Join(pkg, "manifest.json"), string(raw))
	return executable, object{"generation": id, "manifest_sha256": fmt.Sprintf("%x", sha256.Sum256(raw))}
}

func state(t *testing.T, root string, fields object) {
	t.Helper()
	s := object{"schema": 1, "product": "vantare-native", "channel": "testers", "previous": nil}
	maps.Copy(s, fields)
	if s["previous"] == "absent" {
		delete(s, "previous")
	}
	raw, _ := json.Marshal(s)
	write(t, filepath.Join(root, "state.json"), string(raw))
}

func view(executable, root string) View {
	return NewReader(executable, root, "0.0.0", "development").View()
}

func file(path string) object {
	return object{"path": path, "size": 1, "sha256": strings.Repeat("b", 64)}
}

func TestManifestRules(t *testing.T) {
	set := func(key string, value any) func(object) { return func(m object) { m[key] = value } }
	add := func(path string) func(object) {
		return func(m object) { m["files"] = append(m["files"].([]object), file(path)) }
	}
	for name, edit := range map[string]func(object){
		"schema": set("schema", 2), "product": set("product", "other"), "candidate": set("candidate", false),
		"architecture": set("architecture", "arm64"), "data schema": set("data_schema", "v2"),
		"channel": set("channel", "other"), "another channel": set("channel", "beta"),
		"leading zero": set("version", "1.02.3"), "two parts": set("version", "1.2"), "too big": set("version", "65536.0.0"),
		"source": set("source_sha", "abc"), "profile": set("build_profile", "Fast"), "engine": set("engine", 3),
		"no files": set("files", []object{}), "unknown field": set("extra", 1),
		"repeated": add("BIN/vantare-hub.exe"), "device": add("bin/com1.dll"), "data": add("Data/x"),
		"manifest member": add("Manifest.json"), "traversal": add("../x"),
		"hash": func(m object) { m["files"].([]object)[0]["sha256"] = "x" },
	} {
		root := t.TempDir()
		executable, ref := installed(t, root, oldID, edit)
		state(t, root, object{"active": ref})
		if v := view(executable, root); v.Installation != Invalid {
			t.Error(name, v.Installation)
		}
	}
}

func TestStateRules(t *testing.T) {
	for name, edit := range map[string]func(root string, ref, s object){
		"no previous key": func(_ string, _, s object) { s["previous"] = "absent" },
		"schema":          func(_ string, _, s object) { s["schema"] = 2 },
		"product":         func(_ string, _, s object) { s["product"] = "x" },
		"channel":         func(_ string, _, s object) { s["channel"] = "nightly" },
		"manifest hash":   func(_ string, ref, _ object) { ref["manifest_sha256"] = strings.Repeat("0", 64) },
		"no hash":         func(_ string, ref, _ object) { ref["manifest_sha256"] = nil },
		"reference":       func(_ string, ref, _ object) { ref["generation"] = "x" },
		"unknown field":   func(_ string, _, s object) { s["extra"] = 1 },
		"env": func(root string, _, _ object) {
			write(t, filepath.Join(root, "generations", oldID, "bin", ".ENV.local"), "x")
		},
		"no data": func(root string, _, _ object) { os.Remove(filepath.Join(root, "generations", oldID, "data")) },
		"huge state": func(_ string, _, s object) {
			s["previous"] = strings.Repeat("x", 70_000)
		},
	} {
		root := t.TempDir()
		executable, ref := installed(t, root, oldID, nil)
		s := object{"active": ref}
		edit(root, ref, s)
		state(t, root, s)
		if v := view(executable, root); v.Installation != Invalid {
			t.Error(name, v.Installation)
		}
	}
}

func TestPreviousMustBeAnotherUsableGeneration(t *testing.T) {
	root := t.TempDir()
	executable, ref := installed(t, root, oldID, nil)
	_, other := installed(t, root, newID, nil)
	check := func(name string, previous any, want bool) {
		t.Helper()
		state(t, root, object{"active": ref, "previous": previous})
		if v := view(executable, root); v.Installation != Installed || v.Previous != want {
			t.Error(name, v.Installation, v.Previous)
		}
	}
	check("none", nil, false)
	check("itself", ref, false)
	check("nonsense", "x", false)
	check("usable", other, true)
	write(t, filepath.Join(root, "generations", newID, "bin", "extra.dll"), "x")
	check("undeclared file", other, false)
}

func TestAPackageOutsideAnInstallationOnlyNeedsItsManifest(t *testing.T) {
	root := t.TempDir()
	executable, _ := installed(t, root, "package", nil)
	// Fuera de «generations» no hay estado ni huella que atar.
	loose := filepath.Join(root, "loose")
	if err := os.Rename(filepath.Join(root, "generations", "package"), loose); err != nil {
		t.Fatal(err)
	}
	executable = filepath.Join(loose, "bin", filepath.Base(executable))
	if v := view(executable, root); v.Installation != Installed || v.Version != "1.2.3" || v.Channel != "testers" {
		t.Fatalf("%+v", v)
	}
}
