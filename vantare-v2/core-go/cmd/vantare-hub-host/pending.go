//go:build windows

package main

// Piezas que aún no existen en Go. Cada una deja su parte como «sin conexión» o
// «no disponible»; nunca inventa datos ni permisos.

import (
	"vantare/core/internal/domain"
	"vantare/core/internal/hubhost/corelink"
	"vantare/core/internal/hubhost/home"
	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/ipc"
)

// PENDIENTE ipc::Subscriber y control::Feed: sin fotos ni derechos.
type noPhotos struct{}

func (noPhotos) Activity() uint64               { return 0 }
func (noPhotos) Next() (*domain.Snapshot, bool) { return nil, false }
func (noPhotos) Incompatible() bool             { return false }
func (noPhotos) Close() error                   { return nil }
func (noPhotos) SetDemand(ipc.Demand) error     { return module.ErrCoreUnavailable }
func (noPhotos) NextPhoto() *ipc.Photo          { return nil }

type noRights struct{}

func (noRights) Policy() ipc.Policy                          { return ipc.Policy{} }
func (noRights) AccountObservation() *ipc.AccountObservation { return nil }
func (noRights) Close() error                                { return nil }

func coreFeeds(string, string) (photos, source corelink.Photos, sim home.Photos, rights corelink.Rights) {
	return noPhotos{}, noPhotos{}, noPhotos{}, noRights{}
}
