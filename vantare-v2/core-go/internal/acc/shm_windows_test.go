package acc

// Mappings propios: apertura, copia, solo lectura y liberación sin ACC.

import (
	"fmt"
	"os"
	"slices"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestWindowsPageIsReadOnlyStableAndReleased(t *testing.T) {
	name := fmt.Sprintf(`Local\Vantare-ACC-Test-%d`, os.Getpid())
	wideName, err := windows.UTF16PtrFromString(name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := openPage(name, 800); err == nil {
		t.Fatal("abrió un mapping que no existe")
	}
	producer, err := windows.CreateFileMapping(windows.InvalidHandle, nil, windows.PAGE_READWRITE, 0, 800, wideName)
	if err != nil {
		t.Fatal(err)
	}
	address, err := windows.MapViewOfFile(producer, windows.FILE_MAP_WRITE, 0, 0, 800)
	if err != nil {
		t.Fatal(err)
	}
	view := unsafe.Slice(*(**byte)(unsafe.Pointer(&address)), 800)
	want := make([]byte, 800)
	want[0], want[600] = 1, 99
	copy(view, want)
	page, err := openPage(name, 800)
	if err != nil {
		t.Fatal(err)
	}
	var protection windows.MemoryBasicInformation
	consumer := page.(*mappedPage)
	if err := windows.VirtualQuery(consumer.address, &protection, unsafe.Sizeof(protection)); err != nil ||
		protection.Protect != windows.PAGE_READONLY {
		t.Fatalf("protección %#x %v", protection.Protect, err)
	}
	for _, numbered := range []bool{true, false} {
		if got, err := page.stable(numbered); err != nil || !slices.Equal(got, want) {
			t.Fatalf("copia %v: %v", numbered, err)
		}
	}
	// Cerrados el productor y la página, la memoria desaparece.
	if err := windows.UnmapViewOfFile(address); err != nil {
		t.Fatal(err)
	}
	_ = windows.CloseHandle(producer)
	if err := page.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := openPage(name, 800); err == nil {
		t.Fatal("quedó algún handle abierto")
	}
}
