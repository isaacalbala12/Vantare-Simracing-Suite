package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"vantare/core/internal/acc"
	"vantare/core/internal/auto"
	"vantare/core/internal/core"
	"vantare/core/internal/domain"
	"vantare/core/internal/flows"
	"vantare/core/internal/ipc"
	"vantare/core/internal/launcher"
	"vantare/core/internal/lmu"
	"vantare/core/internal/planreserve"
	"vantare/core/internal/rights"
	"vantare/core/internal/runtimeservice"
	"vantare/core/internal/services/diagnostics"
)

type source interface {
	domain.Adapter
	io.Closer
}

func open(ctx context.Context, args Args) (source, float64, error) {
	if args.Live && args.Simulator == "" {
		return auto.New(func(game auto.Game) auto.Source {
			if game == auto.ACC {
				return acc.NewAcc()
			}
			return lmu.NewLmu(ctx)
		}, func() (bool, bool, error) { return launcher.RunningGames(launcher.DefaultDocument()) }), 1, nil
	}
	if args.Simulator == "acc" {
		if args.Live {
			return acc.NewAcc(), 1, nil
		}
		replay, err := acc.OpenReplay(args.Replay)
		if err != nil {
			return nil, 0, err
		}
		return replay, args.Speed, nil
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

// Product son las piezas del núcleo instalado; sin ellas (desarrollo) solo se
// publican las fotos.
type Product struct {
	// Nonce es el secreto del lanzador para mandar en los derechos; vacío sin
	// --managed-rights.
	Nonce string
}

// ReadNonce lee de stdin el arranque de --managed-rights.
func ReadNonce(stdin io.Reader) (string, error) {
	bootstrap, err := ipc.ControlRead[ipc.Bootstrap](stdin)
	if err != nil {
		return "", err
	}
	if len(bootstrap.Nonce) != 64 || strings.Trim(bootstrap.Nonce, "0123456789abcdef") != "" {
		return "", errors.New("bootstrap de derechos inválido")
	}
	return bootstrap.Nonce, nil
}

// Serve lee el simulador de args, calcula y publica las fotos por la tubería
// hasta que ctx se cancele. product puede ser nil.
func Serve(ctx context.Context, args Args, product *Product) (err error) {
	runtime.GOMAXPROCS(2) // dos bastan y evitan hilos que despiertan a buscar trabajo
	// La ablación de medición es de un build de banco que Go no tiene: se rechaza
	// antes de abrir derechos o flujos.
	if _, requested := os.LookupEnv("VANTARE_MEASUREMENT_MODE"); requested {
		return errors.New("VANTARE_MEASUREMENT_MODE requiere un build con feature bench")
	}
	pipe := args.Pipe
	if pipe == "" {
		if pipe, err = ipc.DefaultPipeName(); err != nil {
			return err
		}
	}
	// Nada del bucle espera a quien lea stderr. Se registra primero para que
	// sea lo último en cerrarse.
	stderr, restore := detach()
	defer restore()
	adapter, speed, err := open(ctx, args)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, adapter.Close()) }()
	// Época nueva en cada arranque: los overlays reconstruyen su estado al verla
	// cambiar.
	epoch := uint64(time.Now().UnixMilli())
	c := core.New(epoch)
	defer c.Close()

	var host *rights.Host
	var events *flows.EventHost
	var journal *flows.Journal
	if product != nil {
		engineer := args.EngineerImage
		if engineer == "" {
			image, err := os.Executable()
			if err != nil {
				return err
			}
			engineer = filepath.Join(filepath.Dir(image), "vantare-engineer.exe")
		}
		if host, err = rights.Production(pipe, epoch, product.Nonce, engineer, recordSession); err != nil {
			return err
		}
		defer func() { err = errors.Join(err, host.Close()) }()
		events, err = flows.StartEventHost(flows.EventPipeName(pipe), epoch, args.Recording,
			func(peer ipc.Peer) bool { return peer.IsImage(engineer) })
		if err != nil {
			return err
		}
		defer events.Close()
		journal = flows.NewJournal(events.Base())
	}
	// La tubería solo es del usuario actual (ACL), así que se atiende a
	// cualquier suscriptor de fotos.
	publisher, err := ipc.NewPublisher(pipe, func(*ipc.Peer) bool { return true })
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, publisher.Close()) }()
	// Sin --series-dir no graba y todo lo demás no hace nada.
	directory := args.SeriesDir
	if product == nil {
		directory = ""
	}
	// Con una reproducción no hay sesiones de juego que separar: una sola toma.
	series := runtimeservice.StartSessions(directory, epoch, runtimeservice.StorageHelperPath, args.Live)
	defer series.Finish()
	connect(c, series, journal)

	out := &outputs{series: series, publisher: publisher}
	if product != nil {
		out.host, out.events, out.journal = host, events, journal
	}
	c.Strategy = newAdvisor(ctx, args.Live, publisher.DemandSource())
	return Drive(ctx, c, adapter, speed, publisher.DemandSource(),
		func(failure error) { fmt.Fprintln(stderr, "núcleo:", failure) }, out.cycle)
}

// newAdvisor monta el consejo de estrategia con lo que hay en disco. El consumo
// solo se guarda en vivo: una reproducción no es consumo propio.
func newAdvisor(ctx context.Context, live bool, demand Demand) *strategist {
	var reserves *planReserves
	var use *consumption
	if root, err := ipc.RootFromEnv(); err == nil {
		reserves = watchReserves(ctx, filepath.Join(root.Hub(), planreserve.Name))
		if live {
			use = watchConsumption(ctx, filepath.Join(root.Native(), "consumo"))
		}
	}
	a := newStrategist(demand, reserves)
	a.use = use
	return a
}

// connect hace que el núcleo alimente las series y los eventos.
func connect(c *core.Core, series *runtimeservice.Sessions, journal *flows.Journal) {
	c.Series = series
	if journal != nil {
		c.Events = journal
	}
}

// outputs es a quién se entrega cada foto; sin producto (host nil) solo se graba
// y se publica.
type outputs struct {
	series interface {
		Check(*domain.Snapshot)
		CheckStorage()
		SetDisconnected(bool)
		RecordingEvent() *ipc.RecordingEvent
	}
	host   interface{ Publish(*domain.Snapshot) }
	events interface {
		Publish(*domain.Snapshot, *flows.Journal)
	}
	journal   *flows.Journal
	publisher interface {
		SetRecordingEvent(*ipc.RecordingEvent)
		Publish(*domain.Snapshot) error
	}
	// Un solo búfer: publicador, derechos, eventos y series copian lo que
	// guardan.
	photo domain.Photo
}

func (o *outputs) cycle(c *core.Core, fresh bool) error {
	o.series.SetDisconnected(c.Disconnected())
	// Sin juego no hay fotos nuevas y la caída de storage se publica igual.
	if !fresh {
		o.series.CheckStorage()
		return nil
	}
	c.Latest(&o.photo)
	o.series.Check(&o.photo.Snapshot)
	if o.host != nil {
		o.host.Publish(&o.photo.Snapshot)
		o.events.Publish(&o.photo.Snapshot, o.journal)
		o.publisher.SetRecordingEvent(o.series.RecordingEvent())
	}
	return o.publisher.Publish(&o.photo.Snapshot)
}

func recordSession(simulator string) {
	diagnostics.Record(diagnostics.Usage{Event: diagnostics.LiveSessionStarted, Simulator: simulator})
}
