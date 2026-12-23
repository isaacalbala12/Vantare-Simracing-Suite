package files

import (
	"io/fs"

	"golang.org/x/sys/windows"
)

// Ordinary dice si info, leída de path, es un archivo corriente como lo entiende
// Rust (is_file y no is_symlink): ni carpeta, ni enlace, ni unión, ni
// dispositivo. Una marca que no sustituye a otro nombre, como la que OneDrive
// pone en todo lo sincronizado, sí lo es aunque Go lo llame irregular.
//
// Para carpetas basta info.IsDir() tras os.Lstat: ya excluye enlaces y uniones.
func Ordinary(path string, info fs.FileInfo) bool {
	switch info.Mode().Type() {
	case 0:
		return true
	case fs.ModeIrregular:
	default:
		return false
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return false
	}
	var found windows.Win32finddata
	handle, err := windows.FindFirstFile(name, &found)
	if err != nil {
		return false
	}
	_ = windows.FindClose(handle)
	// El bit de IsReparseTagNameSurrogate: la marca nombra otra cosa.
	const surrogate = 0x20000000
	return found.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 && found.Reserved0&surrogate == 0
}
