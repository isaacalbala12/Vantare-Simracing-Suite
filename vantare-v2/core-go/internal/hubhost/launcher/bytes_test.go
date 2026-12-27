package launcher

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	engine "vantare/core/internal/launcher"
)

// Las dos vías de guardado dejan los bytes congelados de Rust, con lo importado
// ordenado.
func TestLauncherBytes(t *testing.T) {
	want, err := os.ReadFile("../../../../native/hub-host/fixtures/writer-bytes/launcher.json")
	if err != nil {
		t.Fatal(err)
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, want); err != nil {
		t.Fatal(err)
	}
	input := strings.NewReplacer(`"name":"QA","favorite":true`, `"name":"QA","favorite":false`,
		`{"a":[{"a":1,"z":2},3],"z":0}`, `{"z":0,"a":[{"z":2,"a":1},3]}`).Replace(compact.String())
	for _, editor := range []bool{false, true} {
		path := filepath.Join(t.TempDir(), "launcher.json")
		if err := os.WriteFile(path, []byte(input), 0o600); err != nil {
			t.Fatal(err)
		}
		revision := Revision([]byte(input))
		if editor {
			_, document, err := Open(path)
			if err != nil {
				t.Fatal(err)
			}
			draft := draftOf(&document.Profiles[0])
			draft.Favorite = true
			found := &engine.Discovery{Apps: []engine.Detected{{ID: "lmu", Availability: engine.Availability{Launchable: true}}}}
			err = save(path, &draft, revision, found, "", nil)
			if err != nil {
				t.Fatal(err)
			}
		} else {
			m, h := scanned(t, path)
			if _, err := request(t, m, h, "launcher.profile.favorite",
				`{"method":"launcher.profile.favorite","id":"qa","favorite":true,"baseRevision":"`+revision+`"}`); err != nil {
				t.Fatal(err)
			}
		}
		if got, _ := os.ReadFile(path); !bytes.Equal(got, want) {
			t.Errorf("editor %v: %s", editor, got)
		}
	}
}
