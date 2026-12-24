package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"os/signal"
	"time"

	"vantare/core/internal/core"
	"vantare/core/internal/domain"
	"vantare/core/internal/livestrategy"
	"vantare/core/internal/lmu"
)

func estrategia(args []string, out io.Writer) error {
	flags := flag.NewFlagSet("estrategia", flag.ContinueOnError)
	live := flags.Bool("directo", false, "lee el simulador LMU local que ya está en ejecución")
	recording := flags.String("grabacion", "", "reproduce una grabación LMU local")
	duration := flags.Duration("duracion", 20*time.Minute, "duración del escenario")
	timed := flags.Bool("por-tiempo", false, "carrera por tiempo")
	late := flags.Bool("mitad", false, "abre Vantare a mitad de carrera")
	seed := flags.Uint64("semilla", 3049, "semilla del escenario")
	fuelOnly := flags.Bool("solo-combustible", false, "la energía virtual no limita a este coche")
	reserve := flags.Float64("reserva-vueltas", 0.25, "reserva final en vueltas para ambos recursos")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 || (*live && *recording != "") || *duration < 100*time.Second || *duration > 24*time.Hour ||
		math.IsNaN(*reserve) || math.IsInf(*reserve, 0) || *reserve < 0 {
		return errors.New("argumentos de estrategia fuera de rango")
	}
	r := livestrategy.Reserve{Laps: *reserve}
	config := livestrategy.Config{Fuel: r, Energy: r, FuelOnly: *fuelOnly}
	console := strategyConsole{out: out}
	if *live {
		return liveStrategy(config, console.write)
	}
	if *recording == "" {
		_, err := simulateStrategy(strategyScenario{duration: *duration, timed: *timed, late: *late, seed: *seed, config: config}, console.write)
		return err
	}
	return replayStrategy(*recording, config, console.write)
}

func replayStrategy(file string, config livestrategy.Config, write func(time.Duration, livestrategy.Advice) error) (err error) {
	replay, err := lmu.OpenReplay(file)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, replay.Close()) }()
	engine := livestrategy.New(config)
	nucleus := core.New(1)
	defer nucleus.Close()
	var photo domain.Photo
	var last time.Duration
	for {
		now, more := replay.NextRecordedAt()
		if !more {
			return write(last, livestrategy.Advice{Action: livestrategy.Waiting, Reason: "fin de la grabación"})
		}
		last = now
		if err = nucleus.Step(replay, now); err != nil && !errors.Is(err, domain.ErrDisconnected) {
			return err
		}
		nucleus.Latest(&photo)
		if err = write(now, engine.Update(&photo.Snapshot, now)); err != nil {
			return err
		}
	}
}

type strategyConsole struct {
	out      io.Writer
	previous string
}

func (c *strategyConsole) write(at time.Duration, a livestrategy.Advice) error {
	var line string
	switch a.Shown() {
	case livestrategy.Finish:
		line = fmt.Sprintf("Llegas: sobran %.1f vueltas · %s", math.Floor(a.MarginLaps*10)/10, a.Confidence)
	case livestrategy.Stop:
		line = fmt.Sprintf("No llegas por %.1f vueltas · %s · %s", math.Ceil(-a.MarginLaps*10)/10, a.Reason, a.Confidence)
		if a.LastStopLap > 0 {
			line += fmt.Sprintf(" · para entre %d y %d (%d paradas) · carga %.1f L", a.FirstStopLap, a.LastStopLap, a.MinimumStops, math.Ceil(a.Fuel.Add*10)/10)
			if a.HasEnergy {
				line += fmt.Sprintf(" y %.1f %% de energía", math.Ceil(a.Energy.Add*1000)/10)
			}
			if a.SavingPerLap > 0 {
				line += fmt.Sprintf(" · ahorra %.1f %% por vuelta", math.Ceil(a.SavingPerLap*1000)/10)
			}
		}
	default:
		line = a.Reason
	}
	if a.Held != "" {
		line = fmt.Sprintf("En espera desde hace %.0f s (%s) · %s", a.Age.Seconds(), a.Reason, line)
	}
	if line == c.previous {
		return nil
	}
	c.previous = line
	_, err := fmt.Fprintf(c.out, "%s  %s\n", at.Round(time.Millisecond), line)
	return err
}

func liveStrategy(config livestrategy.Config, write func(time.Duration, livestrategy.Advice) error) (err error) {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	source := lmu.NewLmu(ctx)
	defer func() { err = errors.Join(err, source.Close()) }()
	nucleus := core.New(1)
	defer nucleus.Close()
	engine := livestrategy.New(config)
	ticker := time.NewTicker(time.Second / 60)
	defer ticker.Stop()
	start := time.Now()
	var photo domain.Photo
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			now := time.Since(start)
			if err = nucleus.Step(source, now); err != nil && !errors.Is(err, domain.ErrDisconnected) {
				return err
			}
			nucleus.Latest(&photo)
			if err = write(now, engine.Update(&photo.Snapshot, now)); err != nil {
				return err
			}
		}
	}
}
