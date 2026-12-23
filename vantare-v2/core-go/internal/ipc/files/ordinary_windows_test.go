package files

import (
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

// tag pone una marca de reparse sin sustituto de nombre, como las de OneDrive.
// Es de terceros para que ningún filtro del sistema la valide.
func tag(t *testing.T, path string) {
	t.Helper()
	const cloud, setReparsePoint = 0x00000BEE, 0x000900A4
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	handle, err := windows.CreateFile(name, windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(handle)
	// REPARSE_GUID_DATA_BUFFER: etiqueta, largo de los datos, reservado, GUID y
	// cuatro bytes de datos.
	buffer := make([]byte, 8+16+4)
	binary.LittleEndian.PutUint32(buffer, cloud)
	binary.LittleEndian.PutUint16(buffer[4:], 4)
	copy(buffer[8:24], "vantare-qa-tag-1")
	var returned uint32
	if err := windows.DeviceIoControl(handle, setReparsePoint, &buffer[0], uint32(len(buffer)), nil, 0, &returned, nil); err != nil {
		t.Skip("este volumen no deja marcar:", err)
	}
}

func TestOrdinaryIsAFileThatIsNotALink(t *testing.T) {
	root := t.TempDir()
	folder := filepath.Join(root, "carpeta")
	plain, synced := filepath.Join(root, "plano"), filepath.Join(root, "nube")
	if err := os.Mkdir(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{plain, synced} {
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	tag(t, synced)
	junction := filepath.Join(root, "union")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", junction, folder).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	cases := map[string]bool{plain: true, synced: true, folder: false, junction: false, os.DevNull: false}
	link := filepath.Join(root, "enlace")
	if err := os.Symlink(plain, link); err != nil {
		t.Log("sin permiso para crear enlaces simbólicos:", err)
	} else {
		cases[link] = false
	}
	for path, want := range cases {
		info, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := Ordinary(path, info); got != want {
			t.Errorf("%s: %v, se esperaba %v (%v)", path, got, want, info.Mode())
		}
	}
	// Una unión tampoco pasa por carpeta.
	if info, err := os.Lstat(junction); err != nil || info.IsDir() {
		t.Error("la unión parece una carpeta", err)
	}
}
