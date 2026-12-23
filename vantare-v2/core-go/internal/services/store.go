package services

import (
	"errors"

	"vantare/core/internal/hubhost/strict"
)

// Store es el almacén DPAPI de un contexto (lo implementa el paquete de
// licencias y almacenamiento).
type Store interface {
	// Load devuelve el JSON en claro; ErrNotFound si no existe, ErrTooLarge o
	// ErrCorrupt si el blob está dañado y ErrStorage si falla el disco.
	Load(name string) ([]byte, error)
	Save(name string, value any) error
	Remove(name string) error
	QuarantineDated(name string, atMillis uint64) error
	// RetireSession entrega cada copia de "account" y la borra solo si revoke
	// no falla.
	RetireSession(revoke func([]byte) error) error
	RetireCache(name string) error
	Close() error
}

// ReadStrict lee sin efectos: found=false si no existe, damaged si el contenido
// no cumple el esquema. Los fallos de disco no se confunden con daño.
func ReadStrict(s Store, name string, into any) (found, damaged bool, err error) {
	data, err := s.Load(name)
	switch {
	case errors.Is(err, ErrNotFound):
		return false, false, nil
	case errors.Is(err, ErrTooLarge), errors.Is(err, ErrCorrupt):
		return true, true, nil
	case err != nil:
		return false, false, err
	}
	return true, strict.Unmarshal(data, into) != nil, nil
}

// Recover lee una caché o sesión: si está dañada la aparta y responde como si
// no existiera. Los documentos duraderos y los desconocidos dan ErrStorage sin
// tocarse (storage.rs, document_class).
func Recover(s Store, name string, atMillis uint64, into any, valid func() bool) (bool, error) {
	switch name {
	case "account", "oauth-metadata", "account-profile", "roadmap", "report-attempt":
	default:
		return false, ErrStorage
	}
	found, damaged, err := ReadStrict(s, name, into)
	if err != nil || !found {
		return false, err
	}
	if !damaged && (valid == nil || valid()) {
		return true, nil
	}
	return false, s.QuarantineDated(name, atMillis)
}

// Required lee un documento que debe existir y ser válido.
func Required(s Store, name string, into any) error {
	found, damaged, err := ReadStrict(s, name, into)
	switch {
	case err != nil:
		return err
	case !found:
		return ErrNotFound
	case damaged:
		return ErrStorage
	}
	return nil
}
