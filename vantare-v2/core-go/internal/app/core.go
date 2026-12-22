package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"vantare/core/internal/core"
	"vantare/core/internal/domain"
	"vantare/core/internal/ipc"
	"vantare/core/internal/lmu"
)

type source interface {
	domain.Adapter
	io.Closer
}

func open(ctx context.Context, args Args) (source, float64, error) {
	if args.Simulator != "lmu" {
		return nil, 0, errors.New("ACC todavía no está portado a Go")
	}
	if args.Live {
		return lmu.NewLmu(ctx), 1, nil
	}
	var build []string
	if args.HasBuild {
		build = []string{args.Build}
	}
	replay, err := lmu.OpenReplay(args.Replay, build...)
	if err != nil {
		return nil, 0, err
	}
	return replay, args.Speed, nil
}

// Serve lee el simulador de args, calcula y publica las fotos por la tubería
// hasta que ctx se cancele.
func Serve(ctx context.Context, args Args) (err error) {
	pipe := args.Pipe
	if pipe == "" {
		if pipe, err = ipc.DefaultPipeName(); err != nil {
			return err
		}
	}
	adapter, speed, err := open(ctx, args)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, adapter.Close()) }()
	// Época nueva en cada arranque: los overlays reconstruyen su estado al verla
	// cambiar.
	c := core.New(uint64(time.Now().UnixMilli()))
	defer c.Close()
	// La tubería solo es del usuario actual (ACL), así que se atiende a
	// cualquier suscriptor de fotos.
	publisher, err := ipc.NewPublisher(pipe, func(*ipc.Peer) bool { return true })
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, publisher.Close()) }()
	return Drive(ctx, c, adapter, speed, publisher.DemandSource(),
		func(failure error) { fmt.Fprintln(os.Stderr, "núcleo:", failure) },
		func(c *core.Core, fresh bool) error {
			if !fresh {
				return nil
			}
			// El núcleo reutiliza sus fotos y los clientes leen la publicada
			// cuando pueden: se entrega una copia propia.
			snapshot := c.Snapshot().Clone()
			return publisher.Publish(&snapshot)
		})
}
