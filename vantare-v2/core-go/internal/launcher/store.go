package launcher

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// Files es el escritor común de documentos (ipc/files), con bloqueo y reemplazo
// atómico.
type Files interface {
	// Save escribe solo si el archivo contiene expected; nil exige que no exista.
	Save(path string, data, expected []byte, limit int64) error
	// Open lee y valida. Un documento dañado se conserva como .invalid y sus
	// bytes quedan observados; uno protegido o ilegible devuelve observed nil.
	Open(path string, limit int64, parse func([]byte) error) (observed []byte, warning string)
}

// CommonFiles lo enlaza el binario al arrancar.
var CommonFiles Files

func saveFile(path string, data, expected []byte, limit int64) error {
	if CommonFiles == nil {
		return errors.New("escritor de documentos no disponible")
	}
	return CommonFiles.Save(path, data, expected, limit)
}

// readLimited rechaza archivos de entorno y los que superen limit.
func readLimited(path string, limit int64) ([]byte, error) {
	for part := range strings.SplitSeq(filepath.ToSlash(path), "/") {
		if strings.HasPrefix(lowerASCII(part), ".env") {
			return nil, errors.New("no se admiten archivos de entorno")
		}
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("leer %s: %w", path, err)
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, fmt.Errorf("leer %s: %w", path, err)
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("leer %s: supera %d bytes", path, limit)
	}
	return data, nil
}

// Store es el documento y los bytes que el siguiente guardado debe encontrar.
type Store struct {
	Warning  string
	Document Document
	Path     string
	saved    []byte
}

// StoreFromObserved parte de bytes ya leídos: no siembra, archiva ni repara.
func StoreFromObserved(path string, data []byte) (*Store, error) {
	if filepath.IsAbs(path) && !IsLocalPath(path) {
		return nil, errors.New("Launcher requiere un archivo de disco local")
	}
	if len(data) > maxDocument {
		return nil, errors.New("Launcher demasiado grande")
	}
	document, err := DocumentFromBytes(data)
	if err != nil {
		return nil, err
	}
	return &Store{Document: document, Path: path, saved: data}, nil
}

// LoadStore abre el documento; si falta o está dañado parte del catálogo.
func LoadStore(path string) (*Store, error) {
	if filepath.IsAbs(path) && !IsLocalPath(path) {
		return nil, errors.New("Launcher requiere un archivo de disco local")
	}
	if CommonFiles == nil {
		return nil, errors.New("escritor de documentos no disponible")
	}
	store := &Store{Document: DefaultDocument(), Path: path}
	var document Document
	parsed := false
	store.saved, store.Warning = CommonFiles.Open(path, maxDocument, func(data []byte) error {
		var err error
		document, err = DocumentFromBytes(data)
		parsed = err == nil
		return err
	})
	if parsed {
		store.Document = document
	}
	return store, nil
}

// LoadProduction siembra las plantillas en la primera apertura, sin mirar Wails.
func LoadProduction(path string) (*Store, error) {
	store, err := LoadStore(path)
	if err == nil && store.saved == nil && store.Warning == "" {
		err = store.Replace(FreshInstall())
	}
	if err != nil {
		return nil, err
	}
	return store, nil
}

// Replace confirma en memoria solo después de escribir.
func (s *Store) Replace(document Document) error {
	if err := document.Validate(); err != nil {
		return err
	}
	data, err := document.Bytes()
	if err != nil {
		return err
	}
	if err := saveFile(s.Path, data, s.saved, maxDocument); err != nil {
		return err
	}
	s.Document, s.saved = document, data
	return nil
}
