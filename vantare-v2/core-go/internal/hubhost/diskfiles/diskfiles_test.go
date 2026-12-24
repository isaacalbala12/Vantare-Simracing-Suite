package diskfiles

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"vantare/core/internal/hubhost/module"
)

func TestTheCommonWriterKeepsTheContractOfModuleFiles(t *testing.T) {
	var f Files
	path := filepath.Join(t.TempDir(), "doc.json")
	if data, err := f.ReadOptional(path, 16); data != nil || err != nil {
		t.Fatal(data, err)
	}
	options := module.SaveOptions{Limit: 16}
	if err := f.Save(path, []byte("1"), nil, options); err != nil {
		t.Fatal(err)
	}
	if err := f.Save(path, []byte("2"), nil, options); !errors.Is(err, module.ErrFileConflict) {
		t.Fatal("must not exist", err)
	}
	if err := f.Save(path, []byte("2"), []byte("0"), options); !errors.Is(err, module.ErrFileConflict) {
		t.Fatal("changed", err)
	}
	observed, warning := f.Open(path, 16, func([]byte) error { return module.ErrFileUnsupported })
	if observed != nil || warning == "" {
		t.Fatal("a future version is protected")
	}
	observed, warning = f.Open(path, 16, func([]byte) error { return module.ErrFileInvalid })
	if string(observed) != "1" || warning == "" {
		t.Fatal("a damaged document is archived and observed", observed, warning)
	}
	if archive, _ := os.ReadFile(path + ".invalid"); string(archive) != "1" {
		if matches, _ := filepath.Glob(filepath.Join(filepath.Dir(path), "*.invalid")); len(matches) != 1 {
			t.Fatal("no archive")
		}
	}
}
