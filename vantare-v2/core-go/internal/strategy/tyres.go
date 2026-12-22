package strategy

import (
	"cmp"
	"errors"
	"slices"
	"strings"
)

type Fitment struct {
	FrontLeft  string `json:"frontLeft"`
	FrontRight string `json:"frontRight"`
	RearLeft   string `json:"rearLeft"`
	RearRight  string `json:"rearRight"`
}

func (f *Fitment) ids() [4]string {
	return [4]string{f.FrontLeft, f.FrontRight, f.RearLeft, f.RearRight}
}

type TyreInventory struct {
	Maximum int            `json:"maximum"`
	Tyres   []PhysicalTyre `json:"tyres"`
}

type PhysicalTyre struct {
	ID            string `json:"id"`
	Compound      string `json:"compound"`
	Origin        string `json:"origin"`
	Condition     any    `json:"condition"`
	State         string `json:"state"`
	Stints        int    `json:"stints"`
	MountedCorner string `json:"mountedCorner" serde:"default"`
	LockedCorner  string `json:"lockedCorner" serde:"default"`
}

type CurvePoint struct {
	LapInStint   uint32 `json:"lapInStint"`
	DeltaSeconds F64    `json:"deltaSeconds"`
}

type CompoundPace struct {
	Compound                 string       `json:"compound"`
	Presence                 string       `json:"presence"`
	Provenance               any          `json:"provenance"`
	Confidence               any          `json:"confidence"`
	PaceDeltaSeconds         F64          `json:"paceDeltaSeconds"`
	DegradationPerLapSeconds F64          `json:"degradationPerLapSeconds"`
	Curve                    []CurvePoint `json:"curve,omitempty" serde:"default"`
}

// validate además ordena la curva de la copia preparada.
func (c *CompoundPace) validate(input *Input) error {
	if err := require(validCompound(c.Compound) && c.Presence == "valid", "compound/presence"); err != nil {
		return err
	}
	if err := source(c.Provenance, c.Confidence); err != nil {
		return err
	}
	pace, slope := float64(c.PaceDeltaSeconds), float64(c.DegradationPerLapSeconds)
	if err := require(finite(pace) && finite(slope) && slope >= 0, "compound cost"); err != nil {
		return err
	}
	if err := require(len(c.Curve) == 0 || slope == 0, "compound curve and slope cannot coexist"); err != nil {
		return err
	}
	if err := require(len(c.Curve) <= 256, "compound curve >256"); err != nil {
		return err
	}
	ages := map[uint32]bool{}
	for _, p := range c.Curve {
		if err := require(p.LapInStint > 0 && p.LapInStint <= input.RaceLaps && finite(float64(p.DeltaSeconds)) && !ages[p.LapInStint], "compound curve point"); err != nil {
			return err
		}
		ages[p.LapInStint] = true
	}
	c.Curve = slices.Clone(c.Curve)
	slices.SortStableFunc(c.Curve, byLap)
	for lap := uint32(1); lap <= input.RaceLaps; lap++ {
		if err := require(float64(input.BaseLapSeconds.Value)+pace+c.delta(lap) > 0, "compound produces nonpositive lap time"); err != nil {
			return err
		}
	}
	return nil
}

func byLap(a, b CurvePoint) int { return cmp.Compare(a.LapInStint, b.LapInStint) }

func (c *CompoundPace) delta(lap uint32) float64 {
	return sortedCurveDelta(c.Curve, float64(c.DegradationPerLapSeconds), lap, 0)
}

// sortedCurveDelta lee una curva ya ordenada por edad.
func sortedCurveDelta(points []CurvePoint, slope float64, lap uint32, tailFloor float64) float64 {
	if len(points) == 0 {
		return float64(lap-1) * slope
	}
	first, last := points[0], points[len(points)-1]
	if lap <= first.LapInStint {
		return float64(first.DeltaSeconds)
	}
	if lap > last.LapInStint {
		tail := max(tailFloor, 0)
		if len(points) > 1 {
			prev := points[len(points)-2]
			tail = max(tail, float64(last.DeltaSeconds-prev.DeltaSeconds)/float64(last.LapInStint-prev.LapInStint))
		}
		return float64(last.DeltaSeconds) + float64(float64(lap-last.LapInStint)*tail)
	}
	for i := 1; i < len(points); i++ {
		l, r := points[i-1], points[i]
		if lap <= r.LapInStint {
			return float64(l.DeltaSeconds) + float64(float64(lap-l.LapInStint)/float64(r.LapInStint-l.LapInStint)*float64(r.DeltaSeconds-l.DeltaSeconds))
		}
	}
	return float64(last.DeltaSeconds)
}

// choice es un juego montable. Sin inventario es el valor cero.
type choice struct {
	compound string
	fitment  *Fitment
}

func (c choice) equal(o choice) bool {
	return c.compound == o.compound && sameFitment(c.fitment, o.fitment)
}

func sameFitment(a, b *Fitment) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

type tyreOption struct {
	choice choice
	change bool
}

type tyreModel struct {
	compounds map[string]*CompoundPace
	choices   []choice
}

var corners = []string{"front_left", "front_right", "rear_left", "rear_right"}

func safeTyreID(id string) bool {
	alnum := func(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' }
	if id == "" || len(id) > 128 || !alnum(id[0]) {
		return false
	}
	for _, c := range []byte(id) {
		if !alnum(c) && !strings.ContainsRune("._:-", rune(c)) {
			return false
		}
	}
	return true
}

func validateTyre(t *PhysicalTyre) error {
	if err := require(slices.Contains([]string{"event_allocation", "qualifying", "unknown"}, t.Origin), "tyre origin"); err != nil {
		return err
	}
	lo, ok := asF64(get(t.Condition, "minimumRemainingPercent"))
	if !ok {
		return errors.New("invalid_input: condition minimum")
	}
	hi, ok := asF64(get(t.Condition, "maximumRemainingPercent"))
	if !ok {
		return errors.New("invalid_input: condition maximum")
	}
	if err := require(finite(lo) && finite(hi) && lo >= 0 && hi <= 100 && lo <= hi, "tyre condition"); err != nil {
		return err
	}
	if err := evidence(map[string]any{"provenance": get(t.Condition, "provenance"), "confidence": get(t.Condition, "confidence")}); err != nil {
		return err
	}
	kinds := []string{"range", "estimated"}
	if totalCmp(lo, hi) == 0 {
		kinds = []string{"observed", "corrected", "manual", "derived"}
	}
	if err := require(slices.Contains(kinds, str(get(t.Condition, "provenance", "kind"))), "condition evidence kind"); err != nil {
		return err
	}
	locked := slices.Contains(corners, t.LockedCorner)
	isMounted := slices.Contains(corners, t.MountedCorner)
	var valid bool
	switch t.State {
	case "free":
		valid = t.Stints == 0 && t.LockedCorner == "" && t.MountedCorner == ""
	case "mounted":
		if t.Stints == 0 {
			valid = isMounted && t.LockedCorner == ""
		} else {
			valid = isMounted && locked && t.LockedCorner == t.MountedCorner
		}
	case "used":
		valid = t.Stints > 0 && locked && t.MountedCorner == ""
	case "discarded":
		if t.Stints == 0 {
			valid = t.MountedCorner == "" && t.LockedCorner == ""
		} else {
			valid = t.MountedCorner == "" && locked
		}
	}
	return require(valid, "tyre state/corner history")
}

func newTyreModel(input *Input, inventory *TyreInventory, paces []CompoundPace) (tyreModel, error) {
	var m tyreModel
	if inventory == nil && len(paces) == 0 {
		return m, nil
	}
	if inventory == nil {
		return m, errors.New("invalid_input: compoundPace requires tyreInventory")
	}
	if err := require(len(paces) > 0 && input.DegradationPerLapSeconds.Value == 0, "inventory requires compound pace without global degradation"); err != nil {
		return m, err
	}
	if err := require(len(inventory.Tyres) <= inventory.Maximum, "inventory maximum"); err != nil {
		return m, err
	}
	ids := map[string]bool{}
	for i := range inventory.Tyres {
		t := &inventory.Tyres[i]
		safe := safeTyreID(t.ID)
		unique := safe && !ids[t.ID]
		ids[t.ID] = true
		if err := require(unique && validCompound(t.Compound), "physical tyre identity/compound"); err != nil {
			return m, err
		}
		if err := validateTyre(t); err != nil {
			return m, err
		}
	}
	m.compounds = map[string]*CompoundPace{}
	for _, c := range paces {
		if err := c.validate(input); err != nil {
			return m, err
		}
		_, repeated := m.compounds[c.Compound]
		if err := require(!repeated, "duplicate compound parameter"); err != nil {
			return m, err
		}
		m.compounds[c.Compound] = &c
	}
	for _, compound := range sortedKeys(m.compounds) {
		excluded := map[string]bool{}
		for {
			selected := make([]string, 0, 4)
			if !assign(inventory.Tyres, compound, &selected, excluded) {
				break
			}
			for _, id := range selected {
				excluded[id] = true
			}
			m.choices = append(m.choices, choice{compound, &Fitment{selected[0], selected[1], selected[2], selected[3]}})
		}
	}
	return m, nil
}

// assign: primero la rueda ya fijada a esa esquina y luego la identidad física.
func assign(tyres []PhysicalTyre, compound string, chosen *[]string, excluded map[string]bool) bool {
	corner := len(*chosen)
	if corner == 4 {
		return true
	}
	need := corners[corner]
	var candidates []PhysicalTyre
	for _, t := range tyres {
		if t.Compound == compound && t.State != "discarded" && (t.LockedCorner == "" || t.LockedCorner == need) &&
			!excluded[t.ID] && !slices.Contains(*chosen, t.ID) {
			candidates = append(candidates, t)
		}
	}
	slices.SortStableFunc(candidates, func(l, r PhysicalTyre) int {
		if (l.LockedCorner == need) != (r.LockedCorner == need) {
			if l.LockedCorner == need {
				return -1
			}
			return 1
		}
		return strings.Compare(l.ID, r.ID)
	})
	for _, t := range candidates {
		*chosen = append(*chosen, t.ID)
		if assign(tyres, compound, chosen, excluded) {
			return true
		}
		*chosen = (*chosen)[:corner]
	}
	return false
}

func (m *tyreModel) enabled() bool { return len(m.compounds) > 0 }

func (m *tyreModel) initial() []choice {
	if !m.enabled() {
		return []choice{{}}
	}
	var out []choice
	for _, compound := range sortedKeys(m.compounds) {
		if i := slices.IndexFunc(m.choices, func(c choice) bool { return c.compound == compound }); i >= 0 {
			out = append(out, m.choices[i])
		}
	}
	return out
}

func (m *tyreModel) next(current choice) []tyreOption {
	if !m.enabled() {
		return []tyreOption{{change: true}}
	}
	out := []tyreOption{{choice: current}}
	for _, c := range m.choices {
		if !c.equal(current) {
			out = append(out, tyreOption{c, true})
		}
	}
	return out
}

func (m *tyreModel) resolve(compound string, fitment *Fitment, current *choice, change bool) (choice, bool) {
	if !m.enabled() {
		return choice{}, true
	}
	if !change && current != nil {
		ok := current.compound == compound && (fitment == nil || sameFitment(fitment, current.fitment))
		return *current, ok
	}
	for _, c := range m.choices {
		if c.compound == compound && (fitment == nil || sameFitment(fitment, c.fitment)) && (current == nil || !current.equal(c)) {
			return c, true
		}
	}
	return choice{}, false
}

// age son las vueltas que llevan las ruedas montadas (#2691). Con inventario,
// lo que ha rodado ese juego en el plan; sin él, desde el último cambio.
func (c choice) age(usage map[string]uint32, scalarAge uint32) uint32 {
	if c.fitment == nil {
		return scalarAge
	}
	age := uint32(0)
	for _, id := range c.fitment.ids() {
		age = max(age, usage[id])
	}
	return age
}

func (c choice) mounted(usage map[string]uint32, scalarAge uint32) mounted {
	return mounted{c.compound, c.age(usage, scalarAge)}
}

// use apunta las vueltas en el juego; usage no puede ser nil si hay inventario.
func (c choice) use(usage map[string]uint32, laps uint32) {
	if c.fitment != nil {
		for _, id := range c.fitment.ids() {
			usage[id] += laps
		}
	}
}
