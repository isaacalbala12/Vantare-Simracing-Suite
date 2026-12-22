package ipc

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"time"

	"vantare/core/internal/domain"
	"vantare/core/internal/jsonx"
)

func unchanged[T any](v T) T { return v }
func pointer[T any](v T) *T  { return &v }
func toQuality[T, U any](q domain.Quality[T], f func(T) U) WireQuality[U] {
	if q.Level == domain.QualityUnavailable {
		return WireQuality[U]{Tag: QualityUnavailable}
	}
	return WireQuality[U]{Tag: QualityTag(q.Level) + 1, Value: f(q.Value)}
}
func fromQuality[T, U any](q WireQuality[T], f func(T) U) domain.Quality[U] {
	if q.Tag < QualityReliable {
		return domain.Quality[U]{}
	}
	return domain.Quality[U]{Level: domain.QualityLevel(q.Tag - 1), Value: f(q.Value)}
}
func toQualitySlice[T, U any](src []domain.Quality[T], f func(T) U) []WireQuality[U] {
	if len(src) == 0 {
		return nil
	}
	out := make([]WireQuality[U], len(src))
	for i, q := range src {
		out[i] = toQuality(q, f)
	}
	return out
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

func sessionStateToWire(v domain.SessionState) SessionStateDTO { return wireEnum(v, sessionStates) }
func sessionStateFromWire(v SessionStateDTO) domain.SessionState {
	return domainEnum[domain.SessionState](v, sessionStates)
}
func startPhaseToWire(v domain.StartPhase) StartPhaseDTO { return wireEnum(v, startPhases) }
func startPhaseFromWire(v StartPhaseDTO) domain.StartPhase {
	return domainEnum[domain.StartPhase](v, startPhases)
}
func driverRatingToWire(v domain.DriverRating) DriverRatingDTO { return wireEnum(v, ratings) }
func driverRatingFromWire(v DriverRatingDTO) domain.DriverRating {
	return domainEnum[domain.DriverRating](v, ratings)
}
func tyreCompoundToWire(v domain.TyreCompound) TyreCompoundDTO { return wireEnum(v, compounds) }
func tyreCompoundFromWire(v TyreCompoundDTO) domain.TyreCompound {
	return domainEnum[domain.TyreCompound](v, compounds)
}
func poseToWire(v domain.Pose) PoseDTO {
	return PoseDTO{jsonx.F64(v.XM), jsonx.F64(v.YM), jsonx.F64(v.YawRad)}
}
func poseFromWire(v PoseDTO) domain.Pose {
	return domain.Pose{XM: float64(v.XM), YM: float64(v.YM), YawRad: float64(v.YawRad)}
}
func velocityToWire(v [2]float64) [2]jsonx.F64   { return [2]jsonx.F64{jsonx.F64(v[0]), jsonx.F64(v[1])} }
func velocityFromWire(v [2]jsonx.F64) [2]float64 { return [2]float64{float64(v[0]), float64(v[1])} }
func gapToWire(v domain.Gap) GapDTO {
	if v.Kind == domain.GapKindLaps {
		return GapDTO{Laps: &GapDTOLaps{v.Count}}
	}
	return GapDTO{Time: &GapDTOTime{jsonx.F64(v.Seconds)}}
}
func gapFromWire(v GapDTO) domain.Gap {
	if v.Laps != nil {
		return domain.GapLaps(v.Laps.Count)
	}
	return domain.GapTime(float64(v.Time.Seconds))
}

func sessionKindToWire(v domain.SessionKind) SessionKindDTO {
	switch v.Tag {
	case domain.SessionKindQualifying:
		return SessionKindDTO{Qualifying: unitVariant}
	case domain.SessionKindRace:
		return SessionKindDTO{Race: unitVariant}
	case domain.SessionKindOther:
		return SessionKindDTO{Other: pointer(v.Other)}
	default:
		return SessionKindDTO{Practice: unitVariant}
	}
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

func flagsToWire(flags []domain.Flag) []FlagDTO {
	result := make([]FlagDTO, len(flags))
	for i, f := range flags {
		if int(f.Kind.Tag) < len(flagKinds) {
			result[i].Kind = flagKinds[f.Kind.Tag]
		} else {
			result[i].Kind.Other = pointer(f.Kind.Other)
		}
		switch f.Scope.Tag {
		case domain.FlagScopeSector:
			result[i].Scope.Sector = pointer(f.Scope.Sector)
		case domain.FlagScopeCar:
			result[i].Scope.Car = pointer(uint32(f.Scope.Car))
		default:
			result[i].Scope.Session = unitVariant
		}
	}
	return result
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

func SnapshotToDTO(s *domain.Snapshot, delivered Demand) SnapshotDTO {
	origin := OriginDTO{Simulator: s.Origin.Source.Simulator, Kind: wireEnum(s.Origin.Source.Kind, sourceKinds), ReceivedAt: durationToWire(s.Origin.ReceivedAt)}
	if origin.Simulator == "" {
		origin.Simulator = domain.UnknownSimulator
	}
	if s.Origin.HasSourceTime {
		origin.SourceTime = pointer(durationToWire(s.Origin.SourceTime))
	}
	state := StateDTO{
		SourceState:      wireEnum(s.State.SourceState, sourceStates),
		DrivingSituation: wireEnum(s.State.DrivingSituation, situations),
		Capabilities:     capabilitiesToWire(s.State.Capabilities),
		Session:          sessionToWire(&s.State.Session, delivered),
	}
	if delivered.Contains(Flags) {
		state.Flags = toQuality(s.State.Flags, flagsToWire)
	}
	if delivered.carData() && len(s.State.Cars) > 0 {
		state.Cars = make([]CarDTO, len(s.State.Cars))
		for i := range s.State.Cars {
			state.Cars[i] = carToWire(&s.State.Cars[i], delivered)
		}
	}
	if delivered.playerData() && s.State.Player != nil {
		state.Player = pointer(playerToWire(s.State.Player, delivered))
	}
	return SnapshotDTO{Version: DTOVersion, Epoch: s.Epoch, Sequence: s.Sequence, Origin: origin, State: state}
}
func (dto *SnapshotDTO) Snapshot() (domain.Snapshot, error) {
	if dto.Version != DTOVersion {
		return domain.Snapshot{}, VersionError{dto.Version}
	}
	if dto.State.Player != nil && len(dto.State.Player.FuelHistory) > 10 {
		return domain.Snapshot{}, protocol("mÃ¡s de diez vueltas de combustible")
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
	dto := SnapshotToDTO(s, All())
	return appendSnapshot(nil, &dto), nil
}
func SnapshotFromJSON(data []byte) (domain.Snapshot, error)      { return decodeSnapshot(data, false) }
func SnapshotFromSavedJSON(data []byte) (domain.Snapshot, error) { return decodeSnapshot(data, true) }
func decodeSnapshot(data []byte, saved bool) (domain.Snapshot, error) {
	var dto SnapshotDTO
	if err := json.Unmarshal(data, &dto); err != nil {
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
func SnapshotsFromJSON(data []byte) ([]domain.Snapshot, error) {
	if bytes.HasPrefix(bytes.TrimSpace(data), []byte{'['}) {
		var raw []json.RawMessage
		if err := json.Unmarshal(data, &raw); err != nil {
			return nil, err
		}
		if len(raw) == 0 {
			return nil, fmt.Errorf("la escena no contiene fotos")
		}
		photos := make([]domain.Snapshot, len(raw))
		for i, p := range raw {
			photo, err := SnapshotFromSavedJSON(p)
			if err != nil {
				return nil, fmt.Errorf("foto %d: %w", i, err)
			}
			photos[i] = photo
		}
		return photos, nil
	}
	s, err := SnapshotFromSavedJSON(data)
	if err != nil {
		return nil, err
	}
	return []domain.Snapshot{s}, nil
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

type deliveryField struct {
	name   string
	signal Signal
}

func restoreFields(target, previous any, requested, delivered Demand, fields []deliveryField) error {
	current := reflect.ValueOf(target).Elem()
	old := reflect.ValueOf(previous).Elem()
	for _, f := range fields {
		field := current.FieldByName(f.name)
		if !delivered.Contains(f.signal) {
			if requested.Contains(f.signal) && old.IsValid() {
				field.Set(old.FieldByName(f.name))
			} else {
				field.SetZero()
			}
			continue
		}
		spec, _ := current.Type().FieldByName(f.name)
		if q, ok := field.Interface().(interface{ IsZero() bool }); ok && q.IsZero() {
			if spec.Tag.Get("absent") == "true" {
				continue
			}
			return protocol("seÃ±al entregada marcada como no pedida")
		}
		if field.Kind() == reflect.Array {
			for i := range field.Len() {
				if q, ok := field.Index(i).Interface().(interface{ IsZero() bool }); ok && q.IsZero() {
					return protocol("seÃ±al entregada marcada como no pedida")
				}
			}
		}
	}
	return nil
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
	if err := restoreFields(s, oldState, requested, delivered, stateSignals[:]); err != nil {
		return err
	}
	if err := restoreFields(&s.Session, oldSession, requested, delivered, sessionSignals[:]); err != nil {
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
		if err := restoreFields(&s.Cars[i], prior, requested, delivered, carDeliveryFields[:]); err != nil {
			return err
		}
	}
	if s.Player != nil {
		var prior *PlayerDTO
		if oldState != nil && oldState.Player != nil && oldState.Player.Car == s.Player.Car {
			prior = oldState.Player
		}
		if err := restoreFields(s.Player, prior, requested, delivered, playerDeliveryFields[:]); err != nil {
			return err
		}
	}
	return nil
}
