package ipc

// La foto en el cable (ipc/src/dto.rs). Se lee directa al dominio; las formas
// que no coinciden con las del tipo de Go están aquí.

import (
	"fmt"
	"reflect"
	"slices"
	"time"

	"vantare/core/internal/domain"
)

// WireSnapshot es una foto con la versión de contrato con la que llegó.
type WireSnapshot struct {
	Version         uint32 `json:"version" required:"true"`
	domain.Snapshot `flat:"true"`
}

func (w *WireSnapshot) checkVersion() error {
	if w.Version != DTOVersion {
		return VersionError{w.Version}
	}
	return nil
}

// Nombres de cable de los enums del dominio, en el orden de sus constantes. El
// primero vale para lo que se salga de la tabla.
var (
	capabilityNames   = []string{"unsupported", "supported", "with_data", "fresh"}
	situationNames    = []string{"unknown", "on_track", "garage", "paused", "replay"}
	sourceStateNames  = []string{"waiting", "live", "paused", "stale", "lost"}
	sourceKindNames   = []string{"live", "replay"}
	sessionStateNames = []string{"preparing", "running", "interrupted", "finished"}
	startPhaseNames   = []string{"grid", "formation", "countdown", "racing"}
	ratingNames       = []string{"bronze", "silver", "gold", "platinum"}
	compoundNames     = []string{"soft", "medium", "hard", "wet"}

	sessionKindNames = []string{"practice", "qualifying", "race", "other"}
	flagKindNames    = []string{"green", "yellow", "blue", "red", "white", "black", "checkered", "other"}
	flagScopeNames   = []string{"session", "sector", "car"}
	gapNames         = []string{"time", "laps"}
)

func enumName[T ~uint8](names []string, v T) string {
	if int(v) >= len(names) {
		return names[0]
	}
	return names[v]
}

func enumDecoder(names []string) decoder {
	return func(r *reader, v reflect.Value) error {
		text, err := r.text()
		if err != nil {
			return err
		}
		i := slices.IndexFunc(names, func(name string) bool { return name == string(text) })
		if i < 0 {
			return protocol("variante desconocida")
		}
		v.SetUint(uint64(i))
		return nil
	}
}

// read lee el valor siguiente en dst, que es un puntero.
func (r *reader) read(dst any) error {
	v := reflect.ValueOf(dst).Elem()
	return decoderOf(v.Type())(r, v)
}

// domainDecoder es el lector de los tipos del dominio con forma propia en el
// cable, o nil.
func domainDecoder(t reflect.Type) decoder {
	switch t {
	case reflect.TypeFor[domain.Capability]():
		return enumDecoder(capabilityNames)
	case reflect.TypeFor[domain.DrivingSituation]():
		return enumDecoder(situationNames)
	case reflect.TypeFor[domain.SourceState]():
		return enumDecoder(sourceStateNames)
	case reflect.TypeFor[domain.SourceKind]():
		return enumDecoder(sourceKindNames)
	case reflect.TypeFor[domain.SessionState]():
		return enumDecoder(sessionStateNames)
	case reflect.TypeFor[domain.StartPhase]():
		return enumDecoder(startPhaseNames)
	case reflect.TypeFor[domain.DriverRating]():
		return enumDecoder(ratingNames)
	case reflect.TypeFor[domain.TyreCompound]():
		return enumDecoder(compoundNames)
	case reflect.TypeFor[domain.Class](): // [id, nombre]
		return tupleDecoder
	case reflect.TypeFor[time.Duration]():
		return decodeDuration
	case reflect.TypeFor[domain.Origin]():
		return decodeOrigin
	case reflect.TypeFor[domain.SessionKind]():
		return decodeSessionKind
	case reflect.TypeFor[domain.FlagKind]():
		return decodeFlagKind
	case reflect.TypeFor[domain.FlagScope]():
		return decodeFlagScope
	case reflect.TypeFor[domain.Gap]():
		return decodeGap
	case reflect.TypeFor[[]domain.Flag]():
		return decodeFlags
	case reflect.TypeFor[[10]domain.FuelLap]():
		return decodeFuelHistory
	}
	return nil
}

func decodeDuration(r *reader, v reflect.Value) error {
	var d WireDuration
	if err := r.read(&d); err != nil {
		return err
	}
	duration, err := d.duration()
	v.SetInt(int64(duration))
	return err
}

func decodeOrigin(r *reader, v reflect.Value) error {
	var o struct {
		Simulator  string            `json:"simulator" required:"true"`
		Kind       domain.SourceKind `json:"kind" required:"true"`
		SourceTime *time.Duration    `json:"source_time"`
		ReceivedAt time.Duration     `json:"received_at" required:"true"`
	}
	if err := r.read(&o); err != nil {
		return err
	}
	origin := domain.Origin{
		Source:     domain.Source{Simulator: domain.KnownSimulator(o.Simulator), Kind: o.Kind},
		ReceivedAt: o.ReceivedAt,
	}
	if o.SourceTime != nil {
		origin.SourceTime, origin.HasSourceTime = *o.SourceTime, true
	}
	v.Set(reflect.ValueOf(origin))
	return nil
}

func decodeSessionKind(r *reader, v reflect.Value) error {
	k := v.Addr().Interface().(*domain.SessionKind)
	other := int(domain.SessionKindOther)
	i, err := r.variant(sessionKindNames, func(i int) bool { return i == other },
		func(int) error { return r.read(&k.Other) })
	k.Tag = domain.SessionKindTag(i)
	return err
}

func decodeFlagKind(r *reader, v reflect.Value) error {
	k := v.Addr().Interface().(*domain.FlagKind)
	other := int(domain.FlagKindOther)
	i, err := r.variant(flagKindNames, func(i int) bool { return i == other },
		func(int) error { return r.read(&k.Other) })
	k.Tag = domain.FlagKindTag(i)
	return err
}

func decodeFlagScope(r *reader, v reflect.Value) error {
	s := v.Addr().Interface().(*domain.FlagScope)
	i, err := r.variant(flagScopeNames, func(i int) bool { return i != int(domain.FlagScopeSession) },
		func(i int) error {
			if i == int(domain.FlagScopeSector) {
				return r.read(&s.Sector)
			}
			return r.read(&s.Car)
		})
	s.Tag = domain.FlagScopeTag(i)
	return err
}

func decodeGap(r *reader, v reflect.Value) error {
	g := v.Addr().Interface().(*domain.Gap)
	i, err := r.variant(gapNames, func(int) bool { return true }, func(i int) error {
		if i == int(domain.GapKindLaps) {
			var laps struct {
				Count uint32 `json:"count" required:"true"`
			}
			err := r.read(&laps)
			g.Count = laps.Count
			return err
		}
		var lapTime struct {
			Seconds float64 `json:"seconds" required:"true"`
		}
		err := r.read(&lapTime)
		g.Seconds = lapTime.Seconds
		return err
	})
	g.Kind = domain.GapKind(i)
	return err
}

// decodeFlags lee una lista de banderas: vacía y conocida no es lo mismo que sin
// dato, así que [] no queda en nil.
func decodeFlags(r *reader, v reflect.Value) error {
	if err := r.open('['); err != nil {
		return err
	}
	flags := []domain.Flag{}
	for r.next(']') {
		var flag struct {
			Kind  domain.FlagKind  `json:"kind" required:"true"`
			Scope domain.FlagScope `json:"scope" required:"true"`
		}
		if err := r.read(&flag); err != nil {
			return err
		}
		flags = append(flags, domain.Flag{Kind: flag.Kind, Scope: flag.Scope})
	}
	v.Set(reflect.ValueOf(flags))
	return nil
}

// decodeFuelHistory lee la lista de [vuelta, litros], de diez como mucho.
func decodeFuelHistory(r *reader, v reflect.Value) error {
	if err := r.open('['); err != nil {
		return err
	}
	history := v.Addr().Interface().(*[10]domain.FuelLap)
	for n := 0; r.next(']'); n++ {
		if n == len(history) {
			return protocol("más de diez vueltas de combustible")
		}
		var lap struct {
			Lap    uint32
			Liters float64
		}
		if err := tupleDecoder(r, reflect.ValueOf(&lap).Elem()); err != nil {
			return err
		}
		history[n] = domain.FuelLap{Lap: lap.Lap, Liters: lap.Liters, Ok: true}
	}
	return nil
}

// notRequested marca, solo entre la lectura y restore, una calidad que llegó
// como «not_requested» o que no llegó; el dominio no la distingue.
const notRequested = domain.QualityLevel(0xff)

// qualityNames: not_requested y después los niveles del dominio en orden.
var qualityNames = []string{"not_requested", "unavailable", "reliable", "estimated", "stale"}

func isQuality(t reflect.Type) bool {
	return t.Kind() == reflect.Struct && t.NumField() == 2 && t.Field(0).Type == reflect.TypeFor[domain.QualityLevel]()
}

func qualityDecoder(t reflect.Type) decoder {
	value := t.Field(1).Type
	return func(r *reader, v reflect.Value) error {
		if r.peek() != '{' {
			text, err := r.text()
			switch {
			case err != nil:
				return err
			case string(text) == qualityNames[0]:
				v.Field(0).SetUint(uint64(notRequested))
			case string(text) == qualityNames[1]:
				v.Field(0).SetUint(uint64(domain.QualityUnavailable))
			default:
				return protocol("calidad desconocida")
			}
			return nil
		}
		r.pos++
		if !r.next('}') {
			return protocol("calidad inválida")
		}
		key, err := r.key()
		if err != nil {
			return err
		}
		level := slices.IndexFunc(qualityNames, func(name string) bool { return name == string(key) }) - 1
		if level < int(domain.QualityReliable) {
			return protocol("calidad desconocida")
		}
		v.Field(0).SetUint(uint64(level))
		if err := decoderOf(value)(r, v.Field(1)); err != nil {
			return err
		}
		if r.next('}') {
			return protocol("calidad inválida")
		}
		return nil
	}
}

// settle quita la marca de no pedida y dice si la había en una calidad o en una
// lista fija de ellas.
func settle(v reflect.Value) bool {
	switch {
	case isQuality(v.Type()):
		if v.Field(0).Uint() == uint64(notRequested) {
			v.SetZero()
			return true
		}
	case v.Kind() == reflect.Array || v.Kind() == reflect.Slice:
		marked := false
		for i := range v.Len() {
			marked = settle(v.Index(i)) || marked
		}
		return marked && v.Kind() == reflect.Array
	}
	return false
}

// restoreFields aplica a cada campo con etiqueta signal lo entregado: lo no
// entregado se retiene de la anterior (si se pidió) o se vacía. previous puede
// ser nil.
func restoreFields[T any](target, previous *T, requested, delivered Demand) error {
	current := reflect.ValueOf(target).Elem()
	for _, m := range membersOf(current.Type()) {
		if !m.signalled {
			continue
		}
		field := current.FieldByIndex(m.path)
		switch {
		case delivered.Contains(m.signal):
			if settle(field) && !m.absent {
				return protocol("señal entregada marcada como no pedida")
			}
		case requested.Contains(m.signal) && previous != nil:
			field.Set(reflect.ValueOf(previous).Elem().FieldByIndex(m.path))
		default:
			field.SetZero()
		}
	}
	return nil
}

// restore completa una foto recién leída con lo retenido de old, que puede ser
// nil.
func restore(dto, old *domain.Snapshot, requested, delivered Demand) error {
	s := &dto.State
	var oldState *domain.State
	var oldSession *domain.Session
	var oldPlayer *domain.Player
	if old != nil {
		oldState, oldSession, oldPlayer = &old.State, &old.State.Session, old.State.Player
	}
	if requested.carData() && !delivered.carData() {
		s.Cars = nil
		if oldState != nil {
			s.Cars = slices.Clone(oldState.Cars)
		}
	}
	if requested.playerData() && !delivered.playerData() {
		s.Player = nil
		if oldPlayer != nil {
			s.Player = pointer(*oldPlayer)
		}
	}
	if err := restoreFields(s, oldState, requested, delivered); err != nil {
		return err
	}
	if err := restoreFields(&s.Session, oldSession, requested, delivered); err != nil {
		return err
	}
	for i := range s.Cars {
		var prior *domain.Car
		if oldState != nil {
			for j := range oldState.Cars {
				if oldState.Cars[j].ID == s.Cars[i].ID {
					prior = &oldState.Cars[j]
					break
				}
			}
		}
		if err := restoreFields(&s.Cars[i], prior, requested, delivered); err != nil {
			return err
		}
	}
	if s.Player == nil {
		return nil
	}
	if oldPlayer != nil && oldPlayer.Car != s.Player.Car {
		oldPlayer = nil
	}
	return restoreFields(s.Player, oldPlayer, requested, delivered)
}

func SnapshotToJSON(s *domain.Snapshot) ([]byte, error) {
	return AppendSnapshot(nil, s, All()), nil
}
func SnapshotFromJSON(data []byte) (domain.Snapshot, error)      { return decodeSnapshot(data, false) }
func SnapshotFromSavedJSON(data []byte) (domain.Snapshot, error) { return decodeSnapshot(data, true) }

func decodeSnapshot(data []byte, saved bool) (domain.Snapshot, error) {
	var w WireSnapshot
	if err := decodeWire(data, &w); err != nil {
		return domain.Snapshot{}, fmt.Errorf("JSON: %w", err)
	}
	if saved && w.Version >= 7 && w.Version <= 10 {
		w.Version = DTOVersion
		// Esas versiones no medían los tiempos de sesión posteriores.
		t := &w.State.Session.Timing
		*t = domain.SessionTiming{}
	}
	if err := w.checkVersion(); err != nil {
		return domain.Snapshot{}, err
	}
	if err := restore(&w.Snapshot, nil, All(), All()); err != nil {
		return domain.Snapshot{}, err
	}
	return w.Snapshot, nil
}
