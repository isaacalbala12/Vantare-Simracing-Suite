package launcher

import (
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
	"vantare/core/internal/ipc/files"
)

// Canonicalize equivale a std::fs::canonicalize: ruta real `\\?\…` tras
// resolver enlaces, uniones, nombres cortos y mayúsculas.
func Canonicalize(path string) (string, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return "", err
	}
	handle, err := windows.CreateFile(name, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return "", &os.PathError{Op: "canonicalize", Path: path, Err: err}
	}
	defer windows.CloseHandle(handle)
	buffer := make([]uint16, 512)
	for {
		n, err := windows.GetFinalPathNameByHandle(handle, &buffer[0], uint32(len(buffer)), 0)
		if err != nil {
			return "", &os.PathError{Op: "canonicalize", Path: path, Err: err}
		}
		if int(n) <= len(buffer) {
			return windows.UTF16ToString(buffer[:n]), nil
		}
		buffer = make([]uint16, n)
	}
}

// equalASCII es eq_ignore_ascii_case: solo pliega A-Z.
func equalASCII(a, b string) bool {
	return len(a) == len(b) && lowerASCII(a) == lowerASCII(b)
}

// IsLocalPath admite solo rutas absolutas de un disco local, nunca recursos de red.
func IsLocalPath(path string) bool {
	if rest, ok := strings.CutPrefix(path, `\\?\`); ok {
		path = rest
	}
	return len(path) >= 3 && path[1] == ':' && (path[2] == '\\' || path[2] == '/') &&
		('a' <= path[0]|32 && path[0]|32 <= 'z')
}

// IsExecutable indica un archivo existente en disco local.
func IsExecutable(path string) bool {
	if !IsLocalPath(path) {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && files.Ordinary(path, info)
}

// underASCII es un prefijo por componentes: `…\Bob` no contiene a `…\Bobby`.
func underASCII(path, root string) bool {
	split := func(s string) []string {
		return strings.FieldsFunc(s, func(r rune) bool { return r == '\\' || r == '/' })
	}
	parts, want := split(path), split(root)
	if len(parts) < len(want) {
		return false
	}
	for i := range want {
		if !equalASCII(parts[i], want[i]) {
			return false
		}
	}
	return true
}

// IsTrustedInstallPath exige que el destino esté en las raíces administradas o
// en el perfil del propio usuario: es la confianza de un `.lnk` compartido, que
// cualquier usuario local puede plantar. No valida firma ni contenido.
func IsTrustedInstallPath(path string) bool {
	if !IsLocalPath(path) {
		return false
	}
	target, err := Canonicalize(path)
	if err != nil {
		return false
	}
	for _, name := range []string{"ProgramFiles", "ProgramFiles(x86)", "ProgramW6432", "LOCALAPPDATA", "APPDATA", "USERPROFILE"} {
		if value := os.Getenv(name); value != "" {
			if root, err := Canonicalize(filepath.FromSlash(value)); err == nil && underASCII(target, root) {
				return true
			}
		}
	}
	return false
}
