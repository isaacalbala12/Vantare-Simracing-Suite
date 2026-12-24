package lmu

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"time"

	"vantare/core/internal/adapter"
)

// Volcado de campos crudos para resolver dudas de la disposición con el juego
// abierto. No sale ningún texto del juego salvo la clase: ni pilotos, ni
// equipos, ni coches.

const dumpHeader = "clock,game_phase,yellow_state,telemetry_elapsed,index,player,laps,lap_distance,time_into_lap,estimated_lap,lap_start,last_lap,class,in_pits,control,telemetry_lap_start,best_lap_s1,best_lap_s2\n"

// Dump escribe en out una fila por coche cada vez que LMU refresca la
// clasificación, hasta que ctx termine o el juego se cierre. Devuelve las
// clasificaciones escritas.
func Dump(ctx context.Context, out io.Writer) (int, error) {
	source, err := openSource()
	if errors.Is(err, adapter.ErrDisconnected) {
		return 0, errors.New("LMU no está abierto")
	} else if err != nil {
		return 0, err
	}
	defer source.Close()
	if _, err := fmt.Fprintf(out, "# LMU %s\n%s", source.build, dumpHeader); err != nil {
		return 0, err
	}
	frame, scratch := make([]byte, objectOutSize), make([]byte, objectOutSize)
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	d := dumper{out: out}
	for {
		select {
		case <-ctx.Done():
			return d.written, nil
		case <-tick.C:
		}
		switch err := source.readAll(frame, scratch); {
		case errors.Is(err, errUnstable):
			continue
		case errors.Is(err, adapter.ErrDisconnected):
			return d.written, nil
		case err != nil:
			return d.written, err
		}
		if err := d.add(frame); err != nil {
			return d.written, err
		}
	}
}

type dumper struct {
	out     io.Writer
	clock   float64
	phase   byte
	written int
}

// add escribe la imagen si la clasificación ha cambiado desde la anterior.
func (d *dumper) add(b []byte) error {
	clock, phase := f64(b, 1700), b[gamePhaseOffset]
	count := int(i32(b, 1736))
	if count <= 0 || count > maxVehicles || d.written > 0 && clock == d.clock && phase == d.phase {
		return nil
	}
	d.clock, d.phase = clock, phase
	d.written++
	number := func(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
	var rows strings.Builder
	for i := range count {
		row := b[scoringBase+i*scoringStride:]
		elapsed, lapStart := "", ""
		for k := range count {
			if tele := b[telemetryBase+k*telemetryStride:]; i32(tele, 0) == i32(row, 0) {
				elapsed, lapStart = number(f64(tele, 12)), number(f64(tele, 24))
				break
			}
		}
		single := func(at int) string {
			return number(float64(math.Float32frombits(binary.LittleEndian.Uint32(row[at:]))))
		}
		fmt.Fprintf(&rows, "%s,%d,%d,%s,%d,%d,%d,%s,%s,%s,%s,%s,%s,%d,%d,%s,%s,%s\n",
			number(clock), phase, int8(b[1741]), elapsed, i, row[196], i16(row, 100), number(f64(row, 104)),
			number(f64(row, 464)), number(f64(row, 472)), number(f64(row, 256)), number(f64(row, 168)),
			dumpClass(row[200:232]), row[198], int8(row[197]), lapStart, single(528), single(532))
	}
	_, err := io.WriteString(d.out, rows.String())
	return err
}

// dumpClass deja solo letras, cifras, guion y guion bajo: nada que rompa el
// CSV ni texto libre.
func dumpClass(raw []byte) string {
	var out strings.Builder
	for _, c := range raw {
		if c == 0 {
			break
		}
		if c == '-' || c == '_' || c >= '0' && c <= '9' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' {
			out.WriteByte(c)
		}
	}
	return out.String()
}
