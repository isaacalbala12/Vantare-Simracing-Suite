package ipc

import (
	"fmt"
	"reflect"
	"slices"
	"time"

	"vantare/core/internal/domain"
	"vantare/core/internal/jsonx"
)

func unchanged[T any](v T) T { return v }
func pointer[T any](v T) *T  { return &v }
func fromQuality[T, U any](q WireQuality[T], f func(T) U) domain.Quality[U] {
	if q.Tag < QualityReliable {
		return domain.Quality[U]{}
	}
	return domain.Quality[U]{Level: domain.QualityLevel(q.Tag - 1), Value: f(q.Value)}
}
func fromQualitySlice[T, U any](src []WireQuality[T], f func(T) U) []domain.Quality[U] {
	if len(src) == 0 {
		return nil
	}
	out := make([]domain.Quality[U], len(src))
	for i, q := range src {
		out[i] = fromQuality(q, f)
	}
	return out
}
func wireEnum[T ~uint8, U ~string](v T, values []U) U {
	if int(v) >= len(values) {
		return values[0]
	}
	return values[v]
}
func domainEnum[T ~uint8, U ~string](v U, values []U) T { return T(max(0, slices.Index(values, v))) }

var capabilities = []CapabilityDTO{CapabilityDTOUnsupported, CapabilityDTOSupported, CapabilityDTOWithData, CapabilityDTOFresh}
var situations = []DrivingSituationDTO{DrivingSituationDTOUnknown, DrivingSituationDTOOnTrack, DrivingSituationDTOGarage, DrivingSituationDTOPaused, DrivingSituationDTOReplay}
var sourceStates = []SourceStateDTO{SourceStateDTOWaiting, SourceStateDTOLive, SourceStateDTOPaused, SourceStateDTOStale, SourceStateDTOLost}
var sourceKinds = []SourceKindDTO{SourceKindDTOLive, SourceKindDTOReplay}
var sessionStates = []SessionStateDTO{SessionStateDTOPreparing, SessionStateDTORunning, SessionStateDTOInterrupted, SessionStateDTOFinished}
var startPhases = []StartPhaseDTO{StartPhaseDTOGrid, StartPhaseDTOFormation, StartPhaseDTOCountdown, StartPhaseDTORacing}
var ratings = []DriverRatingDTO{DriverRatingDTOBronze, DriverRatingDTOSilver, DriverRatingDTOGold, DriverRatingDTOPlatinum}
var compounds = []TyreCompoundDTO{TyreCompoundDTOSoft, TyreCompoundDTOMedium, TyreCompoundDTOHard, TyreCompoundDTOWet}
var unitVariant = &struct{}{}

func sessionStateFromWire(v SessionStateDTO) domain.SessionState {
	return domainEnum[domain.SessionState](v, sessionStates)
}
func startPhaseFromWire(v StartPhaseDTO) domain.StartPhase {
	return domainEnum[domain.StartPhase](v, startPhases)
}
func driverRatingFromWire(v DriverRatingDTO) domain.DriverRating {
	return domainEnum[domain.DriverRating](v, ratings)
}
func tyreCompoundFromWire(v TyreCompoundDTO) domain.TyreCompound {
	return domainEnum[domain.TyreCompound](v, compounds)
}
func poseFromWire(v PoseDTO) domain.Pose {
	return domain.Pose{XM: float64(v.XM), YM: float64(v.YM), YawRad: float64(v.YawRad)}
}
func velocityFromWire(v [2]jsonx.F64) [2]float64 { return [2]float64{float64(v[0]), float64(v[1])} }
func gapFromWire(v GapDTO) domain.Gap {
	if v.Laps != nil {
		return domain.GapLaps(v.Laps.Count)
	}
	return domain.GapTime(float64(v.Time.Seconds))
}

func sessionKindFromWire(v SessionKindDTO) domain.SessionKind {
	switch {
	case v.Qualifying != nil:
		return domain.SessionKind{Tag: domain.SessionKindQualifying}
	case v.Race != nil:
		return domain.SessionKind{Tag: domain.SessionKindRace}
	case v.Other != nil:
		return domain.SessionKind{Tag: domain.SessionKindOther, Other: *v.Other}
	default:
		return domain.SessionKind{Tag: domain.SessionKindPractice}
	}
}

var flagKinds = [...]FlagKindDTO{
	{Green: unitVariant}, {Yellow: unitVariant}, {Blue: unitVariant}, {Red: unitVariant},
	{White: unitVariant}, {Black: unitVariant}, {Checkered: unitVariant},
}

func flagsFromWire(flags []FlagDTO) []domain.Flag {
	result := make([]domain.Flag, len(flags))
	for i, f := range flags {
		if f.Kind.Other != nil {
			result[i].Kind = domain.FlagKind{Tag: domain.FlagKindOther, Other: *f.Kind.Other}
		} else {
			result[i].Kind.Tag = domain.FlagKindTag(max(0, slices.Index(flagKinds[:], f.Kind)))
		}
		switch {
		case f.Scope.Sector != nil:
			result[i].Scope = domain.FlagScope{Tag: domain.FlagScopeSector, Sector: *f.Scope.Sector}
		case f.Scope.Car != nil:
			result[i].Scope = domain.FlagScope{Tag: domain.FlagScopeCar, Car: domain.CarID(*f.Scope.Car)}
		default:
			result[i].Scope.Tag = domain.FlagScopeSession
		}
	}
	return result
}

func (dto *SnapshotDTO) Snapshot() (domain.Snapshot, error) {
	if dto.Version != DTOVersion {
		return domain.Snapshot{}, VersionError{dto.Version}
	}
	if dto.State.Player != nil && len(dto.State.Player.FuelHistory) > 10 {
		return domain.Snapshot{}, protocol("más de diez vueltas de combustible")
	}
	received, err := dto.Origin.ReceivedAt.duration()
	if err != nil {
		return domain.Snapshot{}, err
	}
	var sourceTime time.Duration
	if dto.Origin.SourceTime != nil {
		sourceTime, err = dto.Origin.SourceTime.duration()
		if err != nil {
			return domain.Snapshot{}, err
		}
	}
	w := &dto.State
	state := domain.State{
		SourceState:      domainEnum[domain.SourceState](w.SourceState, sourceStates),
		DrivingSituation: domainEnum[domain.DrivingSituation](w.DrivingSituation, situations),
		Capabilities:     capabilitiesFromWire(w.Capabilities),
		Session:          sessionFromWire(&w.Session),
		Flags:            fromQuality(w.Flags, flagsFromWire),
	}
	if len(w.Cars) > 0 {
		state.Cars = make([]domain.Car, len(w.Cars))
		for i := range w.Cars {
			state.Cars[i] = carFromWire(&w.Cars[i])
		}
	}
	if w.Player != nil {
		state.Player = pointer(playerFromWire(w.Player))
	}
	origin := domain.Origin{
		Source:     domain.Source{Simulator: domain.KnownSimulator(dto.Origin.Simulator), Kind: domainEnum[domain.SourceKind](dto.Origin.Kind, sourceKinds)},
		SourceTime: sourceTime, HasSourceTime: dto.Origin.SourceTime != nil, ReceivedAt: received,
	}
	return domain.Snapshot{Epoch: dto.Epoch, Sequence: dto.Sequence, Origin: origin, State: state}, nil
}

func SnapshotToJSON(s *domain.Snapshot) ([]byte, error) {
	return AppendSnapshot(nil, s, All()), nil
}
func SnapshotFromJSON(data []byte) (domain.Snapshot, error)      { return decodeSnapshot(data, false) }
func SnapshotFromSavedJSON(data []byte) (domain.Snapshot, error) { return decodeSnapshot(data, true) }
func decodeSnapshot(data []byte, saved bool) (domain.Snapshot, error) {
	var dto SnapshotDTO
	if err := decodeWire(data, &dto); err != nil {
		return domain.Snapshot{}, fmt.Errorf("JSON: %w", err)
	}
	if saved && dto.Version >= 7 && dto.Version <= 10 {
		dto.migrateSavedTiming()
	}
	if dto.Version != DTOVersion {
		return domain.Snapshot{}, VersionError{dto.Version}
	}
	all := All()
	if err := dto.restore(nil, all, all); err != nil {
		return domain.Snapshot{}, err
	}
	return dto.Snapshot()
}
func (dto *SnapshotDTO) migrateSavedTiming() {
	dto.Version = DTOVersion
	s := &dto.State.Session
	s.StartedAtS.Tag = QualityUnavailable
	s.FinishedAtS.Tag = QualityUnavailable
	s.ScheduledEndS.Tag = QualityUnavailable
	s.StartPhase.Tag = QualityUnavailable
	s.DistanceToStartLineM.Tag = QualityUnavailable
	s.NextKind.Tag = QualityUnavailable
	s.NextStartsAtS.Tag = QualityUnavailable
}

// restoreFields aplica a cada campo con etiqueta signal lo entregado: lo no
// entregado se retiene de la anterior (si se pidió) o se vacía.
func restoreFields(target, previous any, requested, delivered Demand) error {
	current := reflect.ValueOf(target).Elem()
	old := reflect.ValueOf(previous).Elem()
	for i := range current.NumField() {
		spec := current.Type().Field(i)
		name, ok := spec.Tag.Lookup("signal")
		if !ok {
			continue
		}
		signal := Signal(slices.Index(signalNames[:], name))
		field := current.Field(i)
		if !delivered.Contains(signal) {
			if requested.Contains(signal) && old.IsValid() {
				field.Set(old.Field(i))
			} else {
				field.SetZero()
			}
			continue
		}
		if notRequested(field) && spec.Tag.Get("absent") != "true" {
			return protocol("señal entregada marcada como no pedida")
		}
	}
	return nil
}

// notRequested mira una calidad, o las de una lista fija.
func notRequested(field reflect.Value) bool {
	if field.Kind() == reflect.Array {
		for i := range field.Len() {
			if notRequested(field.Index(i)) {
				return true
			}
		}
		return false
	}
	q, ok := field.Interface().(interface{ IsZero() bool })
	return ok && q.IsZero()
}

func (dto *SnapshotDTO) restore(old *SnapshotDTO, requested, delivered Demand) error {
	var oldState *StateDTO
	var oldSession *SessionDTO
	if old != nil {
		oldState = &old.State
		oldSession = &old.State.Session
	}
	s := &dto.State
	if requested.carData() && !delivered.carData() {
		s.Cars = nil
		if oldState != nil {
			s.Cars = slices.Clone(oldState.Cars)
		}
	}
	if requested.playerData() && !delivered.playerData() {
		s.Player = nil
		if oldState != nil && oldState.Player != nil {
			s.Player = pointer(*oldState.Player)
		}
	}
	if err := restoreFields(s, oldState, requested, delivered); err != nil {
		return err
	}
	if err := restoreFields(&s.Session, oldSession, requested, delivered); err != nil {
		return err
	}
	for i := range s.Cars {
		var prior *CarDTO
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
	if s.Player != nil {
		var prior *PlayerDTO
		if oldState != nil && oldState.Player != nil && oldState.Player.Car == s.Player.Car {
			prior = oldState.Player
		}
		if err := restoreFields(s.Player, prior, requested, delivered); err != nil {
			return err
		}
	}
	return nil
}
