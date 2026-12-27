package strategy

// Revisión 3 de #3049: pruebas que HOY FALLAN.

import (
	"encoding/binary"
	"os"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
	"vantare/core/internal/ipc/files"
)

// cloudTag pone a path una marca de la clase de las de OneDrive: ni enlace ni
// unión, y Go lo llama irregular. Es de terceros: donde OneDrive está activo, su
// filtro rechaza una marca suya inventada.
func cloudTag(t *testing.T, path string) {
	t.Helper()
	const tag, setReparsePoint = 0x00000BEE, 0x000900A4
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
	binary.LittleEndian.PutUint32(buffer, tag)
	binary.LittleEndian.PutUint16(buffer[4:], 4)
	copy(buffer[8:24], "vantare-qa-tag-1")
	var returned uint32
	if err := windows.DeviceIoControl(handle, setReparsePoint, unsafe.SliceData(buffer), uint32(len(buffer)), nil, 0, &returned, nil); err != nil {
		t.Skip("este volumen no deja marcar el archivo:", err)
	}
}

// Un CSV ya exportado en Documentos (OneDrive) debe poder reemplazarse: Rust lo
// admite (metadata.is_file() y no is_symlink()).
func TestRevision3ExportReplacesASyncedCSV(t *testing.T) {
	r := newRoot(t)
	path := r.file("plan.csv")
	r.write("plan.csv", []byte("viejo"))
	cloudTag(t, path)
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !files.Ordinary(path, info) {
		t.Errorf("no se ve como archivo corriente: %v", info.Mode())
	}
	if err := writeAtomic(path, []byte("nuevo")); err != nil {
		t.Errorf("no se puede reemplazar el CSV sincronizado: %v", err)
	}
	// El sistema sí lo permite: el rechazo es solo nuestro.
	r.write("otro.tmp", []byte("nuevo"))
	if err := os.Rename(r.file("otro.tmp"), path); err != nil {
		t.Fatal("Windows tampoco deja:", err)
	}
}

// La misma comprobación decide «Abrir otro archivo…» y releer el documento.
func TestRevision3SyncedStrategyIsAnOrdinaryFile(t *testing.T) {
	r := newRoot(t)
	r.write("equipo.json", document(t, "2.1.0", "event-1"))
	cloudTag(t, r.file("equipo.json"))
	info, err := os.Lstat(r.file("equipo.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !files.Ordinary(r.file("equipo.json"), info) {
		t.Errorf("no se ve como archivo corriente: %v", info.Mode())
	}
}

// «Guardar como…» limpia su cerrojo, pero el siguiente «Guardar» lo deja en la
// carpeta de la persona (y OneDrive lo sube).
func TestRevision3SavingLeavesNothingBesideTheUserFile(t *testing.T) {
	r, away := newRoot(t), newRoot(t)
	s, _ := opened(t, r)
	must[view](t)(chooseFile(s, modeSaveAs, away.file("equipo.json")))
	makeDirty(t, s)
	must[view](t)(s.save(s.view().Revision))
	for name := range away.listing() {
		if name != "equipo.json" {
			t.Errorf("queda %q junto al archivo del usuario", name)
		}
	}
}

// Un repositorio antiguo dañado no debería dejar Estrategia sin abrir para siempre.
func TestRevision3ADamagedLegacyRepositoryStillLetsStrategyOpen(t *testing.T) {
	r := newRoot(t)
	r.write("strategy-repository.json", []byte(`{"repositoryVersion":"strategy.repository.v1","drafts":[`))
	s := r.state()
	for range 2 {
		if _, err := s.open(); err != nil {
			t.Errorf("Estrategia no abre: %v", err)
		}
	}
}
