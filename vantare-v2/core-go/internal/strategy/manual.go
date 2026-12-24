package strategy

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"vantare/core/internal/jsonx"
)

// ManualEvent guarda el texto del formulario hasta confirmarlo, incluso
// incompleto o no válido.
type ManualEvent struct {
	Name, DurationMinutes, FuelCapacityLiters, PitTransitSeconds, Track, Class         string
	VariantName, VariantNote, VariantMode, RaceLaps, BasePaceSeconds, FuelPerLapLiters string
	VECapacityPercent, VEPerLapPercent, TyreLifeLaps, DegradationSeconds, RefuelRate   string
	VERate, TyreServiceSeconds, FormationSeconds, FuelStep, VEStep, ReserveLaps        string
	ServiceMode, StartAt, Team, DriverName, DriverInitials                             string
}

// ManualField nombra un campo de ManualEvent, en el mismo orden.
type ManualField int

const (
	FieldName ManualField = iota
	FieldDurationMinutes
	FieldFuelCapacityLiters
	FieldPitTransitSeconds
	FieldTrack
	FieldClass
	FieldVariantName
	FieldVariantNote
	FieldVariantMode
	FieldRaceLaps
	FieldBasePaceSeconds
	FieldFuelPerLapLiters
	FieldVECapacityPercent
	FieldVEPerLapPercent
	FieldTyreLifeLaps
	FieldDegradationSeconds
	FieldRefuelRate
	FieldVERate
	FieldTyreServiceSeconds
	FieldFormationSeconds
	FieldFuelStep
	FieldVEStep
	FieldReserveLaps
	FieldServiceMode
	FieldStartAt
	FieldTeam
	FieldDriverName
	FieldDriverInitials
	fieldCount
)

// AllManualFields son todos los campos en orden.
func AllManualFields() []ManualField {
	out := make([]ManualField, fieldCount)
	for i := range out {
		out[i] = ManualField(i)
	}
	return out
}

// IsScalar dice si el campo es del cálculo.
func (f ManualField) IsScalar() bool { return f >= FieldRaceLaps && f <= FieldServiceMode }

// Field da acceso al texto de un campo.
func (m *ManualEvent) Field(f ManualField) *string {
	return reflect.ValueOf(m).Elem().Field(int(f)).Addr().Interface().(*string)
}

func (m *ManualEvent) get(f ManualField) string { return strings.TrimSpace(*m.Field(f)) }

type fieldKey struct {
	field ManualField
	key   string
}

var (
	eventFields = []fieldKey{{FieldName, "name"}, {FieldDurationMinutes, "durationMin"}, {FieldFuelCapacityLiters, "tankLiters"},
		{FieldPitTransitSeconds, "pitLossSeconds"}, {FieldTrack, "track"}, {FieldClass, "cls"}}
	variantFields = []fieldKey{{FieldVariantName, "name"}, {FieldVariantNote, "note"}, {FieldVariantMode, "mode"}}
)

func display(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	data, err := jsonx.Marshal(v)
	if err != nil {
		return ""
	}
	return string(data)
}

func item(v any, index int) any {
	a := arr(v)
	if index < 0 || index >= len(a) {
		return nil
	}
	return a[index]
}

func nativeInput(variant any) (Input, error) {
	var input Input
	err := decodeStrict(get(variant, "overrides", "nativeScalarInput"), &input)
	return input, err
}

// ReadManualEvent rellena el formulario desde el documento.
func ReadManualEvent(doc *Document, eventIndex, variantIndex int) ManualEvent {
	var form ManualEvent
	event := item(get(doc.value, "events"), eventIndex)
	for _, f := range eventFields {
		*form.Field(f.field) = display(get(event, f.key, "value"))
	}
	driver := item(get(event, "drivers"), 0)
	form.StartAt = display(get(event, "startAt", "value"))
	form.Team = display(get(event, "team", "value"))
	form.DriverName = display(get(driver, "name", "value"))
	form.DriverInitials = display(get(driver, "ini", "value"))
	form.BasePaceSeconds = display(get(event, "planningInputs", "overrides", "base_pace_seconds", "value"))
	form.FuelPerLapLiters = display(get(event, "planningInputs", "overrides", "fuel_per_lap_liters", "value"))
	variant := item(get(event, "strategies"), variantIndex)
	for _, f := range variantFields {
		*form.Field(f.field) = display(get(variant, f.key, "value"))
	}
	input, err := nativeInput(variant)
	if err != nil {
		return form
	}
	form.RaceLaps = strconv.FormatUint(uint64(input.RaceLaps), 10)
	for _, c := range []struct {
		to    *string
		value F64
	}{
		{&form.BasePaceSeconds, input.BaseLapSeconds.Value}, {&form.FuelPerLapLiters, input.FuelPerLapLiters.Value},
		{&form.VECapacityPercent, input.VECapacityPercent.Value}, {&form.VEPerLapPercent, input.VEPerLapPercent.Value},
		{&form.TyreLifeLaps, input.TyreLifeLaps.Value}, {&form.DegradationSeconds, input.DegradationPerLapSeconds.Value},
		{&form.RefuelRate, input.PitCost.RefuelRateLPerS.Value}, {&form.VERate, input.PitCost.VERatePPerS.Value},
		{&form.TyreServiceSeconds, input.PitCost.TyreSeconds.Value}, {&form.FormationSeconds, input.Formation.Seconds.Value},
		{&form.FuelStep, input.Discretization.FuelLiters}, {&form.VEStep, input.Discretization.VEPercent},
	} {
		*c.to = strconv.FormatFloat(float64(c.value), 'f', -1, 64)
	}
	form.ReserveLaps = display(get(input.FuelReserve, "laps", "value"))
	form.ServiceMode = input.PitCost.ServiceMode
	return form
}

// ToInput construye y valida la entrada del cálculo.
func (m *ManualEvent) ToInput() (Input, error) {
	input, err := m.buildInput()
	if err != nil {
		return input, err
	}
	return input, input.Validate()
}

// InputField es el escalar que hace fallar ToInput; vacío si los textos no
// forman una entrada o la culpa no es de uno solo.
func (m *ManualEvent) InputField() InputField {
	input, err := m.buildInput()
	if err != nil {
		return ""
	}
	if invalid := input.ValidateField(); invalid != nil {
		return invalid.Field
	}
	return ""
}

func parseNumber(s string) (float64, error) {
	s = strings.TrimSpace(s)
	n, err := strconv.ParseFloat(s, 64)
	if errors.Is(err, strconv.ErrRange) {
		err = nil
	}
	// Rust no acepta hexadecimales ni separadores.
	if err != nil || strings.ContainsAny(s, "xX_") {
		return 0, errors.New("Entrada numérica explícita requerida")
	}
	if !finite(n) {
		return 0, errors.New("Número no finito")
	}
	return n, nil
}

func parseInteger(s, message string) (uint32, error) {
	s = strings.TrimSpace(s)
	if rest, ok := strings.CutPrefix(s, "+"); ok && !strings.HasPrefix(rest, "+") {
		s = rest
	}
	n, err := strconv.ParseUint(s, 10, 32)
	if err != nil {
		return 0, errors.New(message)
	}
	return uint32(n), nil
}

func (m *ManualEvent) buildInput() (Input, error) {
	var input Input
	race, err := parseInteger(m.RaceLaps, "Vueltas enteras requeridas")
	if err != nil {
		return input, err
	}
	var failure error
	number := func(s string) float64 {
		n, err := parseNumber(s)
		if failure == nil {
			failure = err
		}
		return n
	}
	scalar := func(s string) Scalar { return ManualScalar(number(s)) }
	reserve := Manual(F64(number(m.ReserveLaps)))
	input = Input{
		ContractVersion: "strategy.solver.v2",
		RaceLaps:        race,
		BaseLapSeconds:  scalar(m.BasePaceSeconds),
		PitCost: PitCost{
			TransitSeconds: scalar(m.PitTransitSeconds), RefuelRateLPerS: scalar(m.RefuelRate),
			VERatePPerS: scalar(m.VERate), TyreSeconds: scalar(m.TyreServiceSeconds), ServiceMode: strings.TrimSpace(m.ServiceMode),
		},
		Formation:                Formation{Seconds: scalar(m.FormationSeconds), Presence: "valid"},
		Budget:                   Budget{P95Millis: 2000, MaxCandidates: 250_000, MaxIterations: 1_000_000},
		FuelCapacityLiters:       scalar(m.FuelCapacityLiters),
		VECapacityPercent:        scalar(m.VECapacityPercent),
		TyreLifeLaps:             scalar(m.TyreLifeLaps),
		FuelPerLapLiters:         scalar(m.FuelPerLapLiters),
		VEPerLapPercent:          scalar(m.VEPerLapPercent),
		DegradationPerLapSeconds: scalar(m.DegradationSeconds),
		Discretization:           Discretization{F64(number(m.FuelStep)), F64(number(m.VEStep))},
		FuelReserve:              map[string]any{"kind": "laps", "laps": reserve, "selection": reserve["evidence"]},
		Extra:                    map[string]any{},
	}
	return input, failure
}

// Append crea el evento con el formulario; si falla, el documento no cambia.
func (m *ManualEvent) Append(doc *Document) (int, error) {
	name := m.get(FieldName)
	if name == "" {
		return 0, errors.New("Nombre del evento requerido")
	}
	duration, err := parseInteger(m.DurationMinutes, "Duración entera requerida")
	if err != nil {
		return 0, err
	}
	tank, err := parseNumber(m.FuelCapacityLiters)
	if err != nil {
		return 0, err
	}
	pit, err := parseNumber(m.PitTransitSeconds)
	if err != nil {
		return 0, err
	}
	events := arr(get(doc.value, "events"))
	index := len(events)
	id := ""
	for n := 1; n <= index+1 && id == ""; n++ {
		candidate := fmt.Sprintf("native-event-%d", n)
		if !slices.ContainsFunc(events, func(e any) bool { return str(get(e, "id")) == candidate }) {
			id = candidate
		}
	}
	if id == "" {
		return 0, errors.New("No se pudo crear ID")
	}
	event := NewEvent(id, name, duration, tank, pit)
	event["teamMode"] = Manual("solo")
	event["track"], event["cls"], event["team"] = Manual(m.get(FieldTrack)), Manual(m.get(FieldClass)), Manual(m.get(FieldTeam))
	variant := object(event["strategies"].([]any)[0])
	for _, f := range variantFields {
		if v := m.get(f.field); v != "" {
			variant[f.key] = Manual(v)
		}
	}
	if at := m.get(FieldStartAt); at != "" {
		if _, err := jsonx.ParseRFC3339(at); err != nil {
			return 0, errors.New("Salida requerida en RFC 3339 con zona horaria")
		}
		event["startAt"] = Manual(at)
	}
	driver := object(event["drivers"].([]any)[0])
	for _, f := range []fieldKey{{FieldDriverName, "name"}, {FieldDriverInitials, "ini"}} {
		if v := m.get(f.field); v != "" {
			driver[f.key] = Manual(v)
		}
	}
	overrides := map[string]any{}
	for _, f := range []fieldKey{{FieldBasePaceSeconds, "base_pace_seconds"}, {FieldFuelPerLapLiters, "fuel_per_lap_liters"}} {
		if m.get(f.field) != "" {
			n, err := parseNumber(*m.Field(f.field))
			if err != nil {
				return 0, err
			}
			overrides[f.key] = manualOverride(n)
		}
	}
	if len(overrides) > 0 {
		event["planningInputs"] = map[string]any{"overrides": overrides}
	}
	next := *doc
	if err := next.AppendEvent(event); err != nil {
		return 0, err
	}
	if err := next.Put("/activeEventId", id); err != nil {
		return 0, err
	}
	if err := next.Put(fmt.Sprintf("/events/%d/activeStrategyId", index), "variant-1"); err != nil {
		return 0, err
	}
	*doc = next
	return index, nil
}

// Confirm escribe en el documento lo que cambió; todo o nada.
func (m *ManualEvent) Confirm(doc *Document, event, variant int) error {
	next := *doc
	for _, f := range slices.Concat(eventFields, variantFields) {
		pointer := fmt.Sprintf("/events/%d/%s", event, f.key)
		if f.field >= FieldVariantName && f.field <= FieldVariantMode {
			pointer = fmt.Sprintf("/events/%d/strategies/%d/%s", event, variant, f.key)
		}
		var value any = m.get(f.field)
		switch f.field {
		case FieldDurationMinutes:
			n, err := parseInteger(*m.Field(f.field), "Duración entera requerida")
			if err != nil {
				return err
			}
			value = int64(n)
		case FieldFuelCapacityLiters, FieldPitTransitSeconds:
			n, err := parseNumber(*m.Field(f.field))
			if err != nil {
				return err
			}
			value = F64(n)
		}
		if previous, ok := next.Pointer(pointer + "/value"); !ok || !reflect.DeepEqual(previous, value) {
			if err := next.EditSourced(pointer, value); err != nil {
				return err
			}
		}
	}
	for _, f := range []fieldKey{{FieldStartAt, "startAt"}, {FieldTeam, "team"}, {FieldDriverName, "name"}, {FieldDriverInitials, "ini"}} {
		pointer := fmt.Sprintf("/events/%d/%s", event, f.key)
		if f.field == FieldDriverName || f.field == FieldDriverInitials {
			pointer = fmt.Sprintf("/events/%d/drivers/0/%s", event, f.key)
		}
		entered := m.get(f.field)
		previous, exists := next.Pointer(pointer + "/value")
		if !exists && entered == "" {
			continue
		}
		var value any = entered
		if f.field == FieldStartAt {
			if entered == "" {
				value = nil
			} else if _, err := jsonx.ParseRFC3339(entered); err != nil {
				return errors.New("Salida requerida en RFC 3339 con zona horaria")
			}
		}
		if exists && reflect.DeepEqual(previous, value) {
			continue
		}
		var err error
		if exists {
			err = next.EditSourced(pointer, value)
		} else {
			err = next.Put(pointer, Manual(value))
		}
		if err != nil {
			return err
		}
	}
	*doc = next
	return nil
}

func nonEmptyObject(v any) bool { return len(object(v)) > 0 }

func keysWithin(v any, allowed ...string) bool {
	for k := range object(v) {
		if !slices.Contains(allowed, k) {
			return false
		}
	}
	return true
}

// supportedInput nunca resuelve como carrera seca un evento con dimensiones que
// el formulario no lleva.
func (m *ManualEvent) supportedInput(doc *Document, eventIndex, variantIndex int) (Input, error) {
	var none Input
	event := item(get(doc.value, "events"), eventIndex)
	if eventIndex < 0 || eventIndex >= len(arr(get(doc.value, "events"))) {
		return none, errors.New("Selecciona un evento con variante")
	}
	if str(get(event, "source", "value")) != "custom" ||
		!keysWithin(get(event, "planningInputs", "overrides"), "base_pace_seconds", "fuel_per_lap_liters") ||
		len(arr(get(event, "weatherScenarios"))) > 0 ||
		get(event, "planningInputs", "projection") != nil ||
		len(arr(get(event, "drivers"))) > 1 ||
		nonEmptyObject(get(event, "availability")) ||
		len(arr(get(event, "tyreInventory", "sets"))) > 0 ||
		nonEmptyObject(get(event, "tyreInventory", "byCompound")) {
		return none, errors.New("Este evento tiene clima, proyección, pilotos, disponibilidad o inventario que el solver escalar aún no admite")
	}
	input, err := m.ToInput()
	if err != nil {
		return none, err
	}
	variant, ok := doc.Pointer(fmt.Sprintf("/events/%d/strategies/%d", eventIndex, variantIndex))
	if !ok {
		return none, errors.New("Variante ausente")
	}
	if previous, err := nativeInput(variant); err == nil {
		// Solo bloquea lo que el formulario no edita; una versión distinta se
		// conserva, nunca se degrada a esta.
		kind, isText := get(previous.FuelReserve, "kind").(string)
		if previous.ContractVersion != "strategy.solver.v2" || previous.EventRules.MinPitStops != nil ||
			previous.EventRules.MaxPitStops != nil || len(previous.EventRules.RequiredWindows) > 0 ||
			len(previous.EventRules.Extra) > 0 || len(previous.Extra) > 0 || previous.VirtualEnergyReserve != nil ||
			(isText && kind != "laps") {
			return none, errors.New("La entrada guardada tiene reglas o reservas que este formulario aún no edita; no se sustituyen por un cálculo sin ellas")
		}
	} else if get(variant, "overrides", "nativeScalarInput") != nil {
		return none, errors.New("Datos guardados ilegibles; se conservan sin sobrescribir")
	}
	if m.get(FieldVariantMode) != "dry" || str(get(variant, "mode", "value")) != "dry" ||
		nonEmptyObject(get(variant, "tyres")) || !keysWithin(get(variant, "overrides"), "nativeScalarInput") {
		return none, errors.New("La variante contiene modo, neumáticos o restricciones aún no portados; se conservan, pero no se ignoran al calcular")
	}
	return input, nil
}

// Prepare confirma el formulario, guarda la entrada en la variante y la devuelve.
func (m *ManualEvent) Prepare(doc *Document, event, variant int) (Input, error) {
	input, err := m.supportedInput(doc, event, variant)
	if err != nil {
		return input, err
	}
	pointer := fmt.Sprintf("/events/%d/strategies/%d/overrides", event, variant)
	planning := fmt.Sprintf("/events/%d/planningInputs", event)
	next := *doc
	if err := m.Confirm(&next, event, variant); err != nil {
		return input, err
	}
	ensure := func(pointer string) error {
		if v, _ := next.Pointer(pointer); v == nil {
			return next.Put(pointer, map[string]any{})
		}
		return nil
	}
	for _, p := range []string{planning, planning + "/overrides"} {
		if err := ensure(p); err != nil {
			return input, err
		}
	}
	for _, c := range []struct {
		key   string
		value F64
	}{{"base_pace_seconds", input.BaseLapSeconds.Value}, {"fuel_per_lap_liters", input.FuelPerLapLiters.Value}} {
		if err := next.Put(planning+"/overrides/"+c.key, manualOverride(float64(c.value))); err != nil {
			return input, err
		}
	}
	if err := ensure(pointer); err != nil {
		return input, err
	}
	if err := next.Put(pointer+"/nativeScalarInput", input.Value()); err != nil {
		return input, err
	}
	*doc = next
	return input, nil
}

func manualOverride(value float64) map[string]any {
	s := ManualScalar(value)
	return map[string]any{"value": F64(value), "presence": "valid", "provenance": s.Provenance, "confidence": s.Confidence}
}

// SelectEvent marca el evento y la variante activos.
func SelectEvent(doc *Document, event, variant int) error {
	events := arr(get(doc.value, "events"))
	if event < 0 || event >= len(events) {
		return errors.New("Evento ausente")
	}
	next := *doc
	if err := next.Put("/activeEventId", get(events[event], "id")); err != nil {
		return err
	}
	if v := item(get(events[event], "strategies"), variant); v != nil {
		if err := next.Put(fmt.Sprintf("/events/%d/activeStrategyId", event), get(v, "id")); err != nil {
			return err
		}
	}
	*doc = next
	return nil
}
