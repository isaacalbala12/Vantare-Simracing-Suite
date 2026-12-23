//go:build windows

package main

import (
	"path/filepath"
	"vantare/core/internal/guard"

	"vantare/core/internal/hubhost/corelink"
	"vantare/core/internal/ipc"
)

// coreImage es el programa del núcleo: solo de él se aceptan fotos y derechos.
const coreImage = "vantare-core.exe"

func init() { ipc.FeedCatch = guard.Catch }

// openLink conecta las fotos, la vigilancia de la fuente y los derechos. La
// primera suscripción es también la que Inicio enciende y apaga.
func openLink(photo, directory string) (*corelink.Link, *ipc.Subscriber, error) {
	image := filepath.Join(directory, coreImage)
	accept := func(peer *ipc.Peer) bool { return peer.IsImage(image) }
	photos, err := ipc.ConnectRequested(photo, ipc.Demand{}, accept)
	if err != nil {
		return nil, nil, err
	}
	// La cadencia solo limita las fotos seguidas: un cambio de estado llega ya.
	var demand ipc.Demand
	demand.Request(ipc.SessionInfo, 1000)
	source, err := ipc.ConnectRequested(photo, demand, accept)
	if err != nil {
		photos.Close()
		return nil, nil, err
	}
	rights, err := ipc.ConnectAccountFeed(photo, image)
	if err != nil {
		photos.Close()
		source.Close()
		return nil, nil, err
	}
	link, err := corelink.Start(photo, directory, photos, source, rights)
	if err != nil {
		photos.Close()
		source.Close()
		rights.Close()
		return nil, nil, err
	}
	return link, photos, nil
}
