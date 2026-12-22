package strategy

type PitStop struct {
	Lap         uint32 `json:"lap"`
	FuelLiters  F64    `json:"fuelLiters"`
	VEPercent   F64    `json:"vePercent"`
	ChangeTyres bool   `json:"changeTyres"`
	ServiceMode string `json:"serviceMode"`
}

type Evaluation struct {
	TotalSeconds       F64 `json:"totalSeconds"`
	GreenSeconds       F64 `json:"greenSeconds"`
	DegradationSeconds F64 `json:"degradationSeconds"`
	CompoundSeconds    F64 `json:"compoundSeconds"`
	FuelWeightSeconds  F64 `json:"fuelWeightSeconds"`
	SavingSeconds      F64 `json:"savingSeconds"`
	WeatherSeconds     F64 `json:"weatherSeconds"`
	PitSeconds         F64 `json:"pitSeconds"`
	FormationSeconds   F64 `json:"formationSeconds"`
}

func (e *Evaluation) total() {
	e.TotalSeconds = e.FormationSeconds + e.GreenSeconds + e.DegradationSeconds + e.CompoundSeconds +
		e.WeatherSeconds + e.FuelWeightSeconds + e.SavingSeconds + e.PitSeconds
}

func (e *Evaluation) add(o *Evaluation) {
	e.GreenSeconds += o.GreenSeconds
	e.DegradationSeconds += o.DegradationSeconds
	e.CompoundSeconds += o.CompoundSeconds
	e.WeatherSeconds += o.WeatherSeconds
	e.FuelWeightSeconds += o.FuelWeightSeconds
	e.SavingSeconds += o.SavingSeconds
	e.PitSeconds += o.PitSeconds
	e.FormationSeconds += o.FormationSeconds
	e.total()
}

type ResultV2 struct {
	Feasible            bool                  `json:"feasible"`
	Stints              List[uint32]          `json:"stints"`
	PitStops            List[PitStop]         `json:"pitStops"`
	Expected            Evaluation            `json:"expected"`
	FuelStartLiters     F64                   `json:"fuelStartLiters"`
	VEStartPercent      F64                   `json:"veStartPercent"`
	FuelRemainingLiters F64                   `json:"fuelRemainingLiters"`
	VERemainingPercent  F64                   `json:"veRemainingPercent"`
	Best                *DecisionVector       `json:"best,omitempty"`
	Reserve             *ReserveStatus        `json:"reserve,omitempty"`
	WorstCase           *Evaluation           `json:"worstCase,omitempty"`
	Candidates          List[DecisionVector]  `json:"candidates,omitempty"`
	CandidateDetails    List[CandidateDetail] `json:"candidateDetails,omitempty"`
	Variants            List[SolverVariant]   `json:"variants,omitempty"`
	ResolvedInputs      any                   `json:"resolvedInputs,omitempty"`
}

type OptimalityStatus string

const (
	Proven     OptimalityStatus = "proven"
	NotProven  OptimalityStatus = "not_proven"
	NoSolution OptimalityStatus = "no_solution"
)

// SearchProof es la prueba auditable sobre la rejilla efectiva.
type SearchProof struct {
	Algorithm               string         `json:"algorithm"`
	Objective               string         `json:"objective"`
	SearchCompleted         bool           `json:"searchCompleted"`
	Iterations              int            `json:"iterations"`
	PrunedStates            int            `json:"prunedStates"`
	DurationMillis          uint64         `json:"durationMillis"`
	RelativeTimeTolerance   F64            `json:"relativeTimeTolerance"`
	DiscretizationDegraded  bool           `json:"discretizationDegraded"`
	RequestedDiscretization Discretization `json:"requestedDiscretization"`
	EffectiveDiscretization Discretization `json:"effectiveDiscretization"`
	Budget                  Budget         `json:"budget"`
	IncumbentSeconds        *F64           `json:"incumbentSeconds,omitempty"`
	LowerBoundSeconds       *F64           `json:"lowerBoundSeconds,omitempty"`
	AbsoluteGapSeconds      *F64           `json:"absoluteGapSeconds,omitempty"`
}

type OptimalityCertificate struct {
	Model             string           `json:"model"`
	Status            OptimalityStatus `json:"status"`
	Scope             string           `json:"scope"`
	ExploredWorkItems int              `json:"exploredWorkItems"`
	Proof             *SearchProof     `json:"proof,omitempty"`
	Reason            *string          `json:"reason,omitempty"`
	// Paradas con algo fijado a mano; con más de cero, `proven` y `no_solution`
	// hablan solo de los planes que lo respetan.
	FixedStops int `json:"fixedStops,omitempty"`
}

type SolverOutcome struct {
	Certificate OptimalityCertificate `json:"certificate"`
	CostSeconds *F64                  `json:"costSeconds"`
	Result      ResultV2              `json:"result"`
}

func solverOutcome(result ResultV2, status OptimalityStatus, explored int, reason string) SolverOutcome {
	outcome := SolverOutcome{
		Certificate: OptimalityCertificate{
			Model: "strategy.solver.v2", Status: status, Scope: "supported_scalar_subspace",
			ExploredWorkItems: explored,
		},
		Result: result,
	}
	if reason != "" {
		outcome.Certificate.Reason = &reason
	}
	if result.Feasible {
		cost := result.Expected.TotalSeconds
		outcome.CostSeconds = &cost
	}
	return outcome
}

type DecisionVector struct {
	PitStops List[PitDecision]   `json:"pitStops" serde:"default"`
	Stints   List[StintDecision] `json:"stints" serde:"default"`
}

func (d *DecisionVector) UnmarshalJSON(data []byte) error { return unmarshalStrict(data, d) }

type StintDecision struct {
	Index             int      `json:"index" serde:"default"`
	Laps              uint32   `json:"laps"`
	Compound          string   `json:"compound" serde:"default"`
	Driver            string   `json:"driver" serde:"default"`
	SavingLevel       string   `json:"savingLevel" serde:"default"`
	FuelSavedPerLap   F64      `json:"fuelSavedPerLap" serde:"default"`
	VESavedPerLap     F64      `json:"veSavedPerLap" serde:"default"`
	TimeCostPerLap    F64      `json:"timeCostPerLap" serde:"default"`
	SavingCostSeconds F64      `json:"savingCostSeconds" serde:"default"`
	TyreFitment       *Fitment `json:"tyreFitment,omitempty"`
}

type PitDecision struct {
	Lap          uint32   `json:"lap"`
	FuelLiters   F64      `json:"fuelLiters" serde:"default"`
	VEPercent    F64      `json:"vePercent" serde:"default"`
	Compound     string   `json:"compound" serde:"default"`
	Driver       string   `json:"driver" serde:"default"`
	SavingLevel  string   `json:"savingLevel" serde:"default"`
	ServiceMode  string   `json:"serviceMode" serde:"default"`
	ChangeTyres  bool     `json:"changeTyres" serde:"default"`
	PitCostInput any      `json:"pitCostInput,omitempty"`
	PitBreakdown any      `json:"pitBreakdown,omitempty"`
	TyreFitment  *Fitment `json:"tyreFitment,omitempty"`
}

type ResourceReserveStatus struct {
	Resource               string `json:"resource"`
	Configured             bool   `json:"configured"`
	Active                 bool   `json:"active"`
	Kind                   string `json:"kind,omitempty"`
	RequestedLaps          F64    `json:"requestedLaps"`
	RequiredAmount         F64    `json:"requiredAmount"`
	RemainingAmount        F64    `json:"remainingAmount"`
	EffectiveLaps          F64    `json:"effectiveLaps"`
	EffectiveLapsAvailable bool   `json:"effectiveLapsAvailable"`
	Satisfied              bool   `json:"satisfied"`
	Evidence               any    `json:"evidence"`
}

type ReserveStatus struct {
	Satisfied        bool                  `json:"satisfied"`
	EffectiveLaps    F64                   `json:"effectiveLaps"`
	LimitingResource string                `json:"limitingResource,omitempty"`
	Fuel             ResourceReserveStatus `json:"fuel"`
	VirtualEnergy    ResourceReserveStatus `json:"virtualEnergy"`
}

type ResourceRequirement struct {
	FuelLiters F64 `json:"fuelLiters"`
	VEPercent  F64 `json:"vePercent"`
}

type DecisionResourceRequirements struct {
	Initial ResourceRequirement       `json:"initial"`
	Stints  List[ResourceRequirement] `json:"stints"`
	Finish  ResourceRequirement       `json:"finish"`
}
