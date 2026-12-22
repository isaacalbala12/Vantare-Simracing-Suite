package flows

// SeriesStorageState es lo que storage dice tener. Attempted solo se conoce
// tras finish: EOF o caída conservan Finished=false.
type SeriesStorageState struct {
	Watermark uint64
	Finished  bool
	Attempted uint64
}

// TailLost es la cola perdida; false si la grabación no terminó.
func (s SeriesStorageState) TailLost() (uint64, bool) {
	if !s.Finished || s.Attempted < s.Watermark {
		return 0, false
	}
	return s.Attempted - s.Watermark, true
}
