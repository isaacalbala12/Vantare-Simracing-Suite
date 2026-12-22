package domain

// Scope es la identidad de las derivaciones y la retención del núcleo. Es
// comparable con ==.
type Scope struct {
	source    Source
	session   SessionID
	player    CarID
	hasPlayer bool
}

func ScopeOf(source Source, state *State) Scope {
	s := Scope{source: source, session: state.Session.ID}
	if state.Player != nil {
		s.player, s.hasPlayer = state.Player.Car, true
	}
	return s
}
