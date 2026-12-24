package license

import (
	"encoding/binary"
	"strings"
	"syscall"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
	"vantare/core/internal/services"
)

// La carpeta queda solo para el usuario actual, sin heredar nada de arriba.
func TestTheStoreFolderIsPrivateToTheUser(t *testing.T) {
	store := testStore(t)
	descriptor, err := windows.GetNamedSecurityInfo(store.root, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	must(t, err)
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	must(t, err)
	want, err := windows.SecurityDescriptorFromString("D:P(A;OICI;FA;;;" + user.User.Sid.String() + ")")
	must(t, err)
	// Windows puede añadir marcas a la DACL (AI); las entradas deben ser esa sola.
	control, _, err := descriptor.Control()
	must(t, err)
	dacl, _, err := descriptor.DACL()
	must(t, err)
	wanted, _, err := want.DACL()
	must(t, err)
	got, expected := descriptor.String(), want.String()
	if control&windows.SE_DACL_PROTECTED == 0 || dacl.AceCount != wanted.AceCount ||
		got[strings.Index(got, "("):] != expected[strings.Index(expected, "("):] {
		t.Fatal(got, expected)
	}
}

// flagsOf son las marcas con las que DPAPI dice haber protegido el bloque:
// versión, proveedor, versión y GUID de la clave maestra, y marcas.
func flagsOf(t *testing.T, blob []byte) uint32 {
	t.Helper()
	const at = 4 + 16 + 4 + 16
	if len(blob) < at+4 {
		t.Fatal("bloque corto")
	}
	return binary.LittleEndian.Uint32(blob[at:])
}

// Lo guardado es del usuario, no del equipo: con ámbito de máquina lo leería
// cualquier cuenta del PC.
func TestStoredDataIsProtectedForTheUserNotTheMachine(t *testing.T) {
	plain := []byte("secreto")
	ours, err := protect(plain, "contexto")
	must(t, err)
	input := windows.DataBlob{Size: uint32(len(plain)), Data: &plain[0]}
	var output windows.DataBlob
	must(t, windows.CryptProtectData(&input, nil, nil, 0, nil,
		windows.CRYPTPROTECT_UI_FORBIDDEN|windows.CRYPTPROTECT_LOCAL_MACHINE, &output))
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(output.Data)))
	machine := unsafe.Slice(output.Data, output.Size)
	// El control demuestra que la marca se ve; si no, la comprobación no vale.
	if flagsOf(t, machine)&windows.CRYPTPROTECT_LOCAL_MACHINE == 0 {
		t.Fatal("la marca de equipo no aparece en el bloque")
	}
	if flags := flagsOf(t, ours); flags&windows.CRYPTPROTECT_LOCAL_MACHINE != 0 {
		t.Fatalf("protegido para el equipo: %#x", flags)
	}
}

func TestATransientDPAPIFailureIsNotDamage(t *testing.T) {
	for code, want := range map[syscall.Errno]error{
		13: services.ErrCorrupt, 86: services.ErrCorrupt, 87: services.ErrCorrupt,
		0x80090005: services.ErrCorrupt, 0x8009000b: services.ErrCorrupt,
		// Acceso denegado, sin memoria, servicio RPC caído: se reintenta luego.
		5: services.ErrStorage, 8: services.ErrStorage, 1722: services.ErrStorage, 0: services.ErrStorage,
	} {
		if got := dpapiFailure(true, code); got != want {
			t.Error(code, got)
		}
		if got := dpapiFailure(false, code); got != services.ErrStorage {
			t.Error("al proteger", code, got)
		}
	}
}
