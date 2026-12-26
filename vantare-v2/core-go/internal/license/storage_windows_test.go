package license

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
	"vantare/core/internal/services"
)

func TestStoreRustDPAPIContract(t *testing.T) {
	root := t.TempDir()
	const context = "core-rights-v1"
	store, err := OpenStore(root, context)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if another, err := OpenStore(root, context); err != services.ErrBusy {
		if another != nil {
			another.Close()
		}
		t.Fatalf("exclusive owner: %v", err)
	}
	namespace := filepath.Join(root, fmt.Sprintf("%x", sha256.Sum256([]byte(context))))
	path := filepath.Join(namespace, "authority-recovery.dpapi")
	// Match the native Rust call independently of the Go wrapper. DPAPI
	// fixtures encrypted under another Windows user are not portable.
	rustCall := func(in []byte, decrypt bool) []byte {
		t.Helper()
		entropy := []byte(context)
		input := windows.DataBlob{Size: uint32(len(in)), Data: &in[0]}
		context := windows.DataBlob{Size: uint32(len(entropy)), Data: &entropy[0]}
		var output windows.DataBlob
		var err error
		if decrypt {
			err = windows.CryptUnprotectData(&input, nil, &context, 0, nil, 1, &output)
		} else {
			err = windows.CryptProtectData(&input, nil, &context, 0, nil, 1, &output)
		}
		if err != nil {
			t.Fatal(err)
		}
		native := unsafe.Slice(output.Data, output.Size)
		result := bytes.Clone(native)
		clear(native)
		_, _ = windows.LocalFree(windows.Handle(uintptr(unsafe.Pointer(output.Data))))
		return result
	}
	rust := rustCall([]byte("true"), false)
	if err := os.WriteFile(path, rust, 0600); err != nil {
		t.Fatal(err)
	}
	var read bool
	if state, err := readJSON(store, "authority-recovery", &read); state != Value || err != nil || !read {
		t.Fatalf("reading Rust DPAPI layout: %v %v %v", state, err, read)
	}
	if err := store.Save("authority-recovery", false); err != nil {
		t.Fatal(err)
	}
	encrypted, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	plain := rustCall(encrypted, true)
	defer clear(plain)
	if !bytes.Equal(plain, []byte("false")) {
		t.Fatal("Go encrypted a different document")
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenStore(root, context)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if state, err := readJSON(reopened, "authority-recovery", &read); state != Value || err != nil || read {
		t.Fatalf("reopened authority: %v %v %v", state, err, read)
	}
}

func TestStoreDamageAndIOAreDistinct(t *testing.T) {
	store, err := OpenStore(t.TempDir(), "core-rights-v1")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	path, err := store.path("binding")
	if err != nil {
		t.Fatal(err)
	}
	data := []byte("damaged binding fixture")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	var raw json.RawMessage
	if state, err := readJSON(store, "binding", &raw); state != Damaged || err != nil {
		t.Fatalf("damaged DPAPI: %v %v", state, err)
	}
	if err := store.QuarantineDated("binding", 1700000000123); err != nil {
		t.Fatal(err)
	}
	files, err := filepath.Glob(filepath.Join(store.root, "binding-1700000000123-*.corrupto"))
	if err != nil || len(files) != 1 {
		t.Fatalf("archive count %d, error %v", len(files), err)
	}
	if stored, err := os.ReadFile(files[0]); err != nil || !bytes.Equal(stored, data) {
		t.Fatal("quarantine changed the bytes", err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := readJSON(store, "binding", &raw); err != services.ErrStorage {
		t.Fatalf("directory must be an I/O failure: %v", err)
	}
}
