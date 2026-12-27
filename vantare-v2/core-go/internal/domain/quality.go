// Package domain es el modelo común de Vantare, sin simuladores ni E/S.
//
// Unidades SI en todo el modelo; el sufijo del campo la declara: S segundos,
// M metros, Mps m/s, Rad radianes, RadS rad/s, K kelvin, Pa pascales. Sin
// sufijo, una fracción 0–1.
//
// Las etiquetas son las del cable de ipc (required, signal, absent, flat).
package domain

// QualityLevel es la calidad de un valor.
type QualityLevel uint8

const (
	QualityUnavailable QualityLevel = iota // sin valor: la ausencia nunca es 0
	QualityReliable                        // medido o declarado por la fuente y fresco
	QualityEstimated                       // derivado o inferido por el núcleo
	QualityStale                           // último valor conocido, ya no fresco
)

// Quality es un valor con su calidad. El valor cero es Unavailable, y entonces
// Value es siempre el cero de T.
type Quality[T any] struct {
	Level QualityLevel
	Value T
}

func Reliable[T any](v T) Quality[T]  { return Quality[T]{QualityReliable, v} }
func Estimated[T any](v T) Quality[T] { return Quality[T]{QualityEstimated, v} }
func Stale[T any](v T) Quality[T]     { return Quality[T]{QualityStale, v} }

// FromSource es un valor medido por la fuente; ok=false significa que no lo hay.
func FromSource[T any](v T, ok, stale bool) Quality[T] {
	switch {
	case !ok:
		return Quality[T]{}
	case stale:
		return Stale(v)
	}
	return Reliable(v)
}

// FromEstimate es un valor derivado; la caducidad manda sobre la estimación.
func FromEstimate[T any](v T, ok, stale bool) Quality[T] {
	switch {
	case !ok:
		return Quality[T]{}
	case stale:
		return Stale(v)
	}
	return Estimated(v)
}

// StaleIf caduca solo lo fiable; una estimación conserva su autoridad.
func (q Quality[T]) StaleIf(stale bool) Quality[T] {
	if stale && q.Level == QualityReliable {
		q.Level = QualityStale
	}
	return q
}

// Current es el valor mostrable como actual: fiable o estimado.
func (q Quality[T]) Current() (T, bool) {
	if q.Level == QualityReliable || q.Level == QualityEstimated {
		return q.Value, true
	}
	var zero T
	return zero, false
}

// LastKnown es el último valor conocido, aunque esté obsoleto.
func (q Quality[T]) LastKnown() (T, bool) { return q.Value, q.Level != QualityUnavailable }
