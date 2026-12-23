package domain

// IsLive: actividad Live usada por Hub y derechos. Una grabación nunca es Live.
func IsLive(s *Snapshot) bool {
	return s.Origin.Source.Kind == SourceKindLive && s.State.SourceState == SourceStateLive
}
