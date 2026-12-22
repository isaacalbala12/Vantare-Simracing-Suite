package hubhost

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestArguments(t *testing.T) {
	data := t.TempDir()
	args, err := ParseArgs([]string{"--control-stdin", "--pipe", "qa-photo", "--data-dir", data}, "default", "")
	if err != nil || !args.Controlled || args.Pipe != "qa-photo" || args.Env.DataDir != data ||
		args.Env.Recordings != filepath.Join(data, "recordings") {
		t.Fatal(args, err)
	}
	for _, bad := range [][]string{{"--control-stdin", "--control-stdin"}, {"--unknown", "value"}, {"--data-dir", "relative"}, {"--pipe"}, {"--pipe", " "}} {
		if _, err := ParseArgs(bad, "default", ""); err == nil {
			t.Error(bad)
		}
	}
}

func TestTheRecordingsFolderIsExactlyTheOneOfThisInstallation(t *testing.T) {
	base := t.TempDir()
	root, outside := filepath.Join(base, "Vantare"), filepath.Join(base, "fuera")
	for _, folder := range []string{filepath.Join(root, "generations"), filepath.Join(outside, "recordings")} {
		if err := os.MkdirAll(folder, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	single := filepath.Join(root, "recordings")
	accepted := func(value, installation string) bool {
		_, err := ParseArgs([]string{"--recordings-dir", value}, "p", installation)
		return err == nil
	}
	if !accepted(single, root) || !accepted(strings.ToUpper(single), root) {
		t.Fatal("not created yet, or spelled in another case")
	}
	// Un archivo en su sitio no impide arrancar.
	if err := os.WriteFile(single, []byte("x"), 0o644); err != nil || !accepted(single, root) {
		t.Fatal("file", err)
	}
	for why, value := range map[string]string{
		"the root":      root,
		"another":       filepath.Join(root, "generations"),
		"deeper":        root + `\generations\recordings`,
		"inside":        single + `\recordings`,
		"stream":        root + `\recordings:flujo`,
		"trimmed dot":   root + `\recordings.`,
		"trimmed space": root + `\recordings `,
		"device":        root + `\NUL`,
		"outside":       filepath.Join(outside, "recordings"),
		"neighbour":     filepath.Join(base, "Vantare2", "recordings"),
		"dots":          single + `\..\recordings`,
		"network":       `\\servidor\recurso\recordings`,
		"verbatim":      `\\?\` + single,
		"relative":      "recordings",
		"drive only":    "C:recordings",
	} {
		if accepted(value, root) {
			t.Error(why, value)
		}
	}
	if accepted(single, "") {
		t.Error("outside an installation there is no single folder")
	}
}
