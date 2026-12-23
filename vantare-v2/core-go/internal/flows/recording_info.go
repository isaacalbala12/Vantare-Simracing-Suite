package flows

// Junto a cada grabación nueva va un archivo base+RecordingInfoSuffix. Su
// presencia dice que los tiempos salen de un cronómetro (las grabaciones sin él
// traen la estimación por posición) y su contenido, si llegó a haber muestras.
// Rust no lo mira.
const (
	RecordingInfoSuffix = ".info"
	RecordingEmpty      = "empty"
	RecordingHasData    = "data"
)
