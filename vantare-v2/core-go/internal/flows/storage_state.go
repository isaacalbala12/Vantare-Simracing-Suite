package flows

// SeriesStorageState es lo que storage dice tener. Attempted solo se conoce
// tras finish: EOF o caída conservan Finished=false.
type SeriesStorageState struct {
	Watermark uint64
	Finished  bool
	Attempted uint64
}
