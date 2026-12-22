// Package strategy atiende strategy.*: el documento de estrategia del usuario,
// su borrador en memoria, el cálculo, la edición del plan y la exportación.
// Referencia: native/hub-host/src/strategy*.rs. El cálculo y el documento son
// de internal/strategy.
package strategy

import (
	"encoding/json"
	"errors"
	"math"
	"slices"
	"strconv"

	"vantare/core/internal/hubhost/strict"
	"vantare/core/internal/jsonx"
	core "vantare/core/internal/strategy"
)

// List es un Vec de Rust: vacío se escribe [].
type list[T any] = core.List[T]

// Number es un serde_json::Number: se conserva tal como está escrito.
type Number string

// MarshalJSON escribe el literal.
func (n Number) MarshalJSON() ([]byte, error) { return []byte(n), nil }

// UnmarshalJSON admite solo un número finito.
func (n *Number) UnmarshalJSON(data []byte) error {
	if len(data) == 0 || data[0] != '-' && (data[0] < '0' || data[0] > '9') {
		return errors.New("strategy: se esperaba un número")
	}
	if _, err := strconv.ParseFloat(string(data), 64); err != nil {
		return err
	}
	*n = Number(data)
	return nil
}

func (n Number) float() float64 {
	v, _ := strconv.ParseFloat(string(n), 64)
	return v
}

// numberOf es Number::from_f64: nil si no es finito.
func numberOf(v float64) *Number {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return nil
	}
	n := Number(jsonx.AppendFloat(nil, v, 64))
	return &n
}

// enum lee una etiqueta de un conjunto cerrado.
func enum[T ~string](dst *T, data []byte, allowed ...T) error {
	var s string
	if err := json.Unmarshal(data, &s); err != nil {
		return err
	}
	if !slices.Contains(allowed, T(s)) {
		return errors.New("strategy: valor desconocido")
	}
	*dst = T(s)
	return nil
}

type (
	docState    string
	planState   string
	planError   string
	certificate string
	planReason  string
	pitService  string
	fileMode    string
)

const (
	stateReady          docState = "ready"
	stateEmpty          docState = "empty"
	stateRecovered      docState = "recovered"
	stateProtected      docState = "protected"
	stateImportedLegacy docState = "importedLegacy"

	planUncalculated   planState = "uncalculated"
	planCalculating    planState = "calculating"
	planPartial        planState = "partial"
	planFailed         planState = "error"
	planCalculated     planState = "calculated"
	planPendingChanges planState = "pendingChanges"
	planEdited         planState = "edited"

	errorInvalidInput planError = "invalidInput"
	errorFailed       planError = "failed"

	certProven     certificate = "proven"
	certNotProven  certificate = "not_proven"
	certNoSolution certificate = "no_solution"

	reasonBudget        planReason = "searchBudgetExhausted"
	reasonFineGrid      planReason = "fineGridNoFallback"
	reasonUnsatisfiable planReason = "constraintsUnsatisfiable"
	reasonNoPlan        planReason = "noFeasiblePlan"

	serviceParallel   pitService = "parallel"
	serviceSequential pitService = "sequential"

	modeOpen   fileMode = "open"
	modeSaveAs fileMode = "saveAs"

	markNone     = "none"
	markAccepted = "accepted"
	markStale    = "stale"

	acceptedFresh       = "accepted"
	acceptedStale       = "stale"
	acceptedUnreachable = "staleUnreachable"

	causeResource = "resourceExhausted"
	causeReserve  = "reserveNotMet"
	causeSchedule = "scheduleMismatch"
	causeOther    = "other"

	editInvalidSchedule = "invalidSchedule"
	editRulesConflict   = "eventRulesConflict"
	editNotPreserved    = "scheduleNotPreserved"
	editFailed          = "failed"

	issueBelowMin   = "belowMin"
	issueAboveMax   = "aboveMax"
	issueNoRange    = "noRange"
	issueBeyondLife = "beyondLife"

	amountFuel = "fuelLiters"
	amountVE   = "vePercent"

	refusalNegative      = "negative"
	refusalAboveCapacity = "aboveCapacity"
	refusalOffGrid       = "offGrid"
	refusalNotInUse      = "notInUse"
)

func (c *certificate) UnmarshalJSON(data []byte) error {
	return enum(c, data, certProven, certNotProven, certNoSolution)
}
func (r *planReason) UnmarshalJSON(data []byte) error {
	return enum(r, data, reasonBudget, reasonFineGrid, reasonUnsatisfiable, reasonNoPlan)
}
func (s *pitService) UnmarshalJSON(data []byte) error {
	return enum(s, data, serviceParallel, serviceSequential)
}
func (m *fileMode) UnmarshalJSON(data []byte) error { return enum(m, data, modeOpen, modeSaveAs) }

// Fields son los 13 campos del evento tal como los escribe el formulario.
type Fields struct {
	Name               string `json:"name"`
	DurationMinutes    string `json:"durationMinutes"`
	FuelCapacityLiters string `json:"fuelCapacityLiters"`
	PitTransitSeconds  string `json:"pitTransitSeconds"`
	Track              string `json:"track"`
	Class              string `json:"class"`
	VariantName        string `json:"variantName"`
	VariantNote        string `json:"variantNote"`
	VariantMode        string `json:"variantMode"`
	StartAt            string `json:"startAt"`
	Team               string `json:"team"`
	DriverName         string `json:"driverName"`
	DriverInitials     string `json:"driverInitials"`
}

// SolverFields son las 15 entradas del cálculo.
type SolverFields struct {
	BasePaceSeconds    string `json:"basePaceSeconds"`
	FuelPerLapLiters   string `json:"fuelPerLapLiters"`
	RaceLaps           string `json:"raceLaps"`
	VECapacityPercent  string `json:"veCapacityPercent"`
	VEPerLapPercent    string `json:"vePerLapPercent"`
	TyreLifeLaps       string `json:"tyreLifeLaps"`
	DegradationSeconds string `json:"degradationSeconds"`
	RefuelRate         string `json:"refuelRate"`
	VERate             string `json:"veRate"`
	TyreServiceSeconds string `json:"tyreServiceSeconds"`
	FormationSeconds   string `json:"formationSeconds"`
	FuelStep           string `json:"fuelStep"`
	VEStep             string `json:"veStep"`
	ReserveLaps        string `json:"reserveLaps"`
	ServiceMode        string `json:"serviceMode"`
}

// ComputeForm es el formulario entero.
type ComputeForm struct {
	Fields Fields       `json:"fields"`
	Inputs SolverFields `json:"inputs"`
}

// fieldNames son los 28 campos del formulario en el orden de core.ManualField.
var fieldNames = [...]string{
	"name", "durationMinutes", "fuelCapacityLiters", "pitTransitSeconds", "track", "class",
	"variantName", "variantNote", "variantMode", "raceLaps", "basePaceSeconds", "fuelPerLapLiters",
	"veCapacityPercent", "vePerLapPercent", "tyreLifeLaps", "degradationSeconds", "refuelRate",
	"veRate", "tyreServiceSeconds", "formationSeconds", "fuelStep", "veStep", "reserveLaps",
	"serviceMode", "startAt", "team", "driverName", "driverInitials",
}

type variant struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type eventSummary struct {
	ID           string        `json:"id"`
	Name         string        `json:"name"`
	Class        string        `json:"class"`
	Track        string        `json:"track"`
	Drivers      uint32        `json:"drivers"`
	Strategies   list[variant] `json:"strategies"`
	HasInputs    bool          `json:"hasInputs"`
	AcceptedPlan string        `json:"acceptedPlan"`
}

type fileName struct {
	Name string `json:"name"`
}

type view struct {
	Revision         string             `json:"revision"`
	State            docState           `json:"state"`
	Events           list[eventSummary] `json:"events"`
	ActiveEventID    *string            `json:"activeEventId"`
	ActiveStrategyID *string            `json:"activeStrategyId"`
	Dirty            bool               `json:"dirty"`
	Plan             planView           `json:"plan"`
	File             *fileName          `json:"file"`
	Form             *ComputeForm       `json:"form"`
}

type planView struct {
	State      planState        `json:"state"`
	ComputeID  *uint32          `json:"computeId"`
	Result     *calculationView `json:"result"`
	Error      *planError       `json:"error"`
	ErrorField *string          `json:"errorField"`
	Edit       *editView        `json:"edit"`
	Accepted   *acceptedView    `json:"accepted"`
}

type calculationView struct {
	Certificate *certificate `json:"certificate"`
	Steps       serviceSteps `json:"steps"`
	Degraded    bool         `json:"degraded"`
	Reason      *planReason  `json:"reason"`
	Metrics     *metrics     `json:"metrics"`
	Timeline    *timeline    `json:"timeline"`
}

type serviceSteps struct {
	FuelLiters *Number `json:"fuelLiters"`
	VEPercent  *Number `json:"vePercent"`
}

type metrics struct {
	TotalSeconds            Number  `json:"totalSeconds"`
	Laps                    uint32  `json:"laps"`
	PitCount                uint32  `json:"pitCount"`
	FuelReserveRealLaps     *Number `json:"fuelReserveRealLaps"`
	FuelReserveRequiredLaps Number  `json:"fuelReserveRequiredLaps"`
}

type timeline struct {
	Pilot            string      `json:"pilot"`
	BasePaceSeconds  Number      `json:"basePaceSeconds"`
	FuelStartLiters  Number      `json:"fuelStartLiters"`
	FuelFinishLiters Number      `json:"fuelFinishLiters"`
	VEStartPercent   Number      `json:"veStartPercent"`
	VEFinishPercent  Number      `json:"veFinishPercent"`
	Stints           list[stint] `json:"stints"`
	Pits             list[pit]   `json:"pits"`
}

type stint struct {
	FromLap uint32 `json:"fromLap"`
	ToLap   uint32 `json:"toLap"`
}

type pit struct {
	Lap         uint32     `json:"lap"`
	FuelLiters  Number     `json:"fuelLiters"`
	VEPercent   Number     `json:"vePercent"`
	ChangeTyres bool       `json:"changeTyres"`
	Service     pitService `json:"service"`
	PitSeconds  Number     `json:"pitSeconds"`
	Pinned      pinned     `json:"pinned"`
}

type pinned struct {
	FuelLiters  bool `json:"fuelLiters"`
	VEPercent   bool `json:"vePercent"`
	ChangeTyres bool `json:"changeTyres"`
}

// acceptedPlan es lo que el documento guarda en `acceptedPlan`.
type acceptedPlan struct {
	AcceptedAt string          `json:"acceptedAt"`
	Entries    ComputeForm     `json:"entries"`
	Result     calculationView `json:"result"`
}

type unreachable struct {
	Cause   string  `json:"cause"`
	FailLap *uint32 `json:"failLap"`
}

type change struct {
	Field  string  `json:"field"`
	Before *string `json:"before"`
	After  *string `json:"after"`
}

type comparison struct {
	Same         bool   `json:"same"`
	DeltaSeconds Number `json:"deltaSeconds"`
}

type acceptedView struct {
	State       string          `json:"state"`
	AcceptedAt  string          `json:"acceptedAt"`
	Saved       bool            `json:"saved"`
	Result      calculationView `json:"result"`
	Changes     list[change]    `json:"changes"`
	Unreachable *unreachable    `json:"unreachable"`
	Compare     *comparison     `json:"compare"`
}

type editView struct {
	Stints    list[stint]    `json:"stints"`
	Stops     list[editStop] `json:"stops"`
	CanReset  bool           `json:"canReset"`
	Error     *string        `json:"error"`
	Cause     *editCause     `json:"cause"`
	Automatic *automaticPlan `json:"automatic"`
}

// editCause: hoy solo «fixedAmountUnreachable».
type editCause struct {
	Kind string `json:"kind"`
	Stop uint32 `json:"stop"`
}

type automaticPlan struct {
	TotalSeconds     Number `json:"totalSeconds"`
	FuelFinishLiters Number `json:"fuelFinishLiters"`
	VEFinishPercent  Number `json:"veFinishPercent"`
}

type editStop struct {
	Lap        uint32     `json:"lap"`
	MinLap     uint32     `json:"minLap"`
	MaxLap     uint32     `json:"maxLap"`
	FuelLiters Number     `json:"fuelLiters"`
	VEPercent  Number     `json:"vePercent"`
	Fixed      stopFixed  `json:"fixed"`
	PitSeconds Number     `json:"pitSeconds"`
	Limits     stopLimits `json:"limits"`
	Tyres      stopTyres  `json:"tyres"`
}

type stopTyres struct {
	LifeLaps    *uint32 `json:"lifeLaps"`
	ArrivalLaps uint32  `json:"arrivalLaps"`
	KeptLaps    uint32  `json:"keptLaps"`
	Issue       *string `json:"issue"`
}

type stopFixed struct {
	FuelLiters  *Number `json:"fuelLiters"`
	VEPercent   *Number `json:"vePercent"`
	ChangeTyres *bool   `json:"changeTyres"`
}

// stopLimits: «unavailable» (sin datos) o «exact» con los dos recursos.
type stopLimits struct {
	Kind string        `json:"kind"`
	Fuel *amountLimits `json:"fuel,omitempty"`
	VE   *amountLimits `json:"ve,omitempty"`
}

type amountRange struct {
	Min Number `json:"min"`
	Max Number `json:"max"`
}

// amountLimits: «unused» no lleva más; «used» lleva los cuatro, aunque sean null.
type amountLimits struct {
	Kind    string
	Arrival *amountRange
	Range   *amountRange
	Issue   *string
	FailLap *uint32
}

type usedLimits struct {
	Kind    string       `json:"kind"`
	Arrival *amountRange `json:"arrival"`
	Range   *amountRange `json:"range"`
	Issue   *string      `json:"issue"`
	FailLap *uint32      `json:"failLap"`
}

func (a amountLimits) MarshalJSON() ([]byte, error) {
	if a.Kind != "used" {
		return jsonx.Marshal(struct {
			Kind string `json:"kind"`
		}{a.Kind})
	}
	return jsonx.Marshal(usedLimits(a))
}

func (a *amountLimits) UnmarshalJSON(data []byte) error {
	var v usedLimits
	if err := strict.Unmarshal(data, &v); err != nil {
		return err
	}
	*a = amountLimits(v)
	return nil
}

// Las respuestas.

type viewReply struct {
	Value view `json:"value"`
}

type exportText struct {
	Text string `json:"text"`
}

type textReply struct {
	Value exportText `json:"value"`
}

// exportFile: «ticket» (con el nombre sugerido), «saved» (con el archivo) o
// «cancelled».
type exportFile struct {
	Kind          string    `json:"kind"`
	SuggestedName *string   `json:"suggestedName,omitempty"`
	File          *fileName `json:"file,omitempty"`
}

type fileReply struct {
	Value exportFile `json:"value"`
}

// Las peticiones.

type revisionParams struct {
	Revision string `json:"revision"`
}

type selectParams struct {
	EventID    string `json:"eventId"`
	StrategyID string `json:"strategyId"`
	Revision   string `json:"revision"`
}

type createParams struct {
	Revision         string        `json:"revision"`
	Fields           Fields        `json:"fields"`
	BasePaceSeconds  *string       `json:"basePaceSeconds"`
	FuelPerLapLiters *string       `json:"fuelPerLapLiters"`
	Inputs           *SolverFields `json:"inputs"`
}

type confirmParams struct {
	EventID    string        `json:"eventId"`
	StrategyID string        `json:"strategyId"`
	Revision   string        `json:"revision"`
	Fields     Fields        `json:"fields"`
	Inputs     *SolverFields `json:"inputs"`
}

type computeParams struct {
	EventID    string      `json:"eventId"`
	StrategyID string      `json:"strategyId"`
	Revision   string      `json:"revision"`
	Form       ComputeForm `json:"form"`
}

type cancelParams struct {
	ComputeID uint32 `json:"computeId"`
}

type planParams struct {
	Revision  string `json:"revision"`
	ComputeID uint32 `json:"computeId"`
}

type boundaryParams struct {
	Revision  string `json:"revision"`
	ComputeID uint32 `json:"computeId"`
	Index     uint32 `json:"index"`
	Lap       uint32 `json:"lap"`
}

type moveParams struct {
	Revision  string `json:"revision"`
	ComputeID uint32 `json:"computeId"`
	Index     uint32 `json:"index"`
	Delta     int8   `json:"delta"`
}

// stopParams: las tres claves son obligatorias; null es «automático» y omitirla
// no lo es.
type stopParams struct {
	Revision    string  `json:"revision"`
	ComputeID   uint32  `json:"computeId"`
	Index       uint32  `json:"index"`
	FuelLiters  *Number `json:"fuelLiters" strict:"required"`
	VEPercent   *Number `json:"vePercent" strict:"required"`
	ChangeTyres *bool   `json:"changeTyres" strict:"required"`
}

type pickParams struct {
	Mode     fileMode `json:"mode"`
	Revision string   `json:"revision"`
}

// exportTarget: la propuesta en pantalla (con su computeId) o el plan aceptado.
type exportTarget struct {
	Kind      string  `json:"kind"`
	ComputeID *uint32 `json:"computeId,omitempty"`
}

func (t *exportTarget) UnmarshalJSON(data []byte) error {
	type plain exportTarget
	var v plain
	if err := strict.Unmarshal(data, &v); err != nil {
		return err
	}
	if !(v.Kind == "proposal" && v.ComputeID != nil || v.Kind == "accepted" && v.ComputeID == nil) {
		return errors.New("strategy: destino de exportación no válido")
	}
	*t = exportTarget(v)
	return nil
}

type exportParams struct {
	Revision string       `json:"revision"`
	Target   exportTarget `json:"target"`
}

// pickedFile es la respuesta del proceso principal; path null es «cancelado».
type pickedFile struct {
	ID   uint32  `json:"id"`
	Path *string `json:"path" strict:"required"`
}
