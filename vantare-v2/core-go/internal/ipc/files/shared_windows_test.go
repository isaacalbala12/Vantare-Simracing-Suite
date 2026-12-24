package files

import (
	"io"
	"os"
	"path/filepath"
	"testing"
)

// Un lector abierto no impide que otro sustituya el documento de forma atómica.
func TestAnOpenReaderDoesNotBlockTheAtomicReplacement(t *testing.T) {
	path := filepath.Join(t.TempDir(), "status.json")
	if err := os.WriteFile(path, []byte("old"), 0o666); err != nil {
		t.Fatal(err)
	}
	reader, err := OpenShared(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	if err := Save(path, []byte("new"), Replace, DefaultOptions()); err != nil {
		t.Fatal("the writer was blocked by a reader:", err)
	}
	before, err := io.ReadAll(reader)
	after, errAfter := Read(path, 16)
	if err != nil || errAfter != nil || string(before) != "old" || string(after) != "new" {
		t.Fatal(string(before), string(after), err, errAfter)
	}
}
