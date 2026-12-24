package ipc

import (
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"vantare/core/internal/domain"
)

type Signal uint8

const (
	Cars Signal = iota
	SessionInfo
	SessionClock
	TrackName
	TrackLength
	LapsRemaining
	Positions
	LapCount
	LapTimes
	Gaps
	ClassGaps
	Relative
	PitStatus
	Flags
	Spatial
	Velocity
	Pedals
	Clutch
	Steering
	Powertrain
	FuelLevel
	FuelEstimate
	Delta
	Sectors
	LapProgress
	Weather
	Damage
	Penalties
	LiveStrategy
	signalCount
)

var signalNames = [signalCount]string{
	"cars", "session_info", "session_clock", "track_name", "track_length", "laps_remaining", "positions", "lap_count", "lap_times", "gaps", "class_gaps", "relative", "pit_status", "flags", "spatial", "velocity", "pedals", "clutch", "steering", "powertrain", "fuel_level", "fuel_estimate", "delta", "sectors", "lap_progress", "weather", "damage", "penalties", "live_strategy",
}

func (s Signal) String() string {
	if s >= signalCount {
		return "unknown"
	}
	return signalNames[s]
}
func (s Signal) bit() uint64 { return 1 << s }

const carSignals = 1<<Cars | 1<<Positions | 1<<LapCount | 1<<LapTimes | 1<<Gaps | 1<<ClassGaps | 1<<Relative | 1<<PitStatus | 1<<Spatial | 1<<Velocity | 1<<Sectors | 1<<LapProgress | 1<<Penalties
const playerSignals = carSignals | 1<<Pedals | 1<<Clutch | 1<<Steering | 1<<Powertrain | 1<<FuelLevel | 1<<FuelEstimate | 1<<Delta | 1<<Damage | 1<<LiveStrategy
const allSignals = 1<<signalCount - 1

type Demand struct {
	mask      uint64
	intervals [signalCount]uint16
}

func All() Demand                            { return DemandFromMask(allSignals) }
func DemandFromMask(mask uint64) Demand      { return Demand{mask: mask & allSignals} }
func (d Demand) Mask() uint64                { return d.mask }
func (d Demand) Contains(signal Signal) bool { return d.mask&signal.bit() != 0 }
func (d Demand) IsEmpty() bool               { return d.mask == 0 }
func (d Demand) Covers(other Demand) bool    { return d.mask&other.mask == other.mask }
func (d Demand) carData() bool               { return d.mask&carSignals != 0 }
func (d Demand) playerData() bool            { return d.mask&playerSignals != 0 }

func (d *Demand) Request(signal Signal, intervalMS uint16) {
	if signal >= signalCount {
		return
	}
	if signal != Cars && signal.bit()&carSignals != 0 {
		d.Request(Cars, intervalMS)
	}
	if d.Contains(signal) {
		intervalMS = min(intervalMS, d.intervals[signal])
	}
	d.mask |= signal.bit()
	d.intervals[signal] = min(intervalMS, 5000)
}

func (d Demand) Validate() error {
	if d.carData() && !d.Contains(Cars) {
		return protocol("señales por coche sin identidad")
	}
	for _, interval := range d.intervals {
		if interval > 5000 {
			return protocol("cadencia de demanda supera 5 s")
		}
	}
	return nil
}

func (d Demand) MarshalJSON() ([]byte, error) {
	return d.appendJSON(nil), nil
}
func (d Demand) appendJSON(body []byte) []byte {
	start := len(body)
	body = append(body, '{')
	for signal := range signalCount {
		if !d.Contains(signal) {
			continue
		}
		if len(body) > start+1 {
			body = append(body, ',')
		}
		body = appendJSONString(body, signal.String())
		body = append(body, ':')
		body = strconv.AppendUint(body, uint64(d.intervals[signal]), 10)
	}
	return append(body, '}')
}

func (Demand) customJSON() {}
func (d *Demand) UnmarshalJSON(data []byte) error {
	fields, err := objectMembers(data)
	if err != nil {
		return err
	}
	var value Demand
	for s, k := range signalNames {
		raw, ok := fields[k]
		if !ok {
			continue
		}
		delete(fields, k)
		value.mask |= Signal(s).bit()
		if string(raw) == "null" {
			return protocol("cadencia nula")
		}
		if err := json.Unmarshal(raw, &value.intervals[s]); err != nil {
			return err
		}
	}
	for key := range fields {
		return fmt.Errorf("señal desconocida %q", key)
	}
	*d = value
	return nil
}

// slack es lo que una foto puede adelantarse a su cadencia. Van cada 16,67 ms con
// algunas décimas de baile: a 33 ms justos, una de cada treinta entregas llegaba
// «pronto» y el overlay se quedaba 50 ms sin moverse.
const slack = time.Millisecond

type cadence struct {
	seen uint64
	last [signalCount]time.Duration
}

func (c *cadence) due(d Demand, now time.Duration, reset bool) Demand {
	if reset {
		c.seen = 0
	}
	c.seen &= d.mask
	var out Demand
	for s := range signalCount {
		b := s.bit()
		if d.mask&b == 0 {
			continue
		}
		if c.seen&b == 0 || max(now-c.last[s], 0) >= time.Duration(d.intervals[s])*time.Millisecond-slack {
			c.seen |= b
			c.last[s] = now
			out.mask |= b
			out.intervals[s] = d.intervals[s]
		}
	}
	return out
}

type SignalState uint8

const (
	NotRequested SignalState = iota
	Requested
)

type Photo struct {
	Snapshot  *domain.Snapshot
	Demand    Demand
	Recording *RecordingEvent
}

func Full(snapshot *domain.Snapshot) Photo { return Photo{Snapshot: snapshot, Demand: All()} }
func (p Photo) SignalState(s Signal) SignalState {
	if p.Demand.Contains(s) {
		return Requested
	}
	return NotRequested
}
