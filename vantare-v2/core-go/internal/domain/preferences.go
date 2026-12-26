package domain

type Units uint8

const (
	UnitsMetric Units = iota
	UnitsImperial
)

type Language uint8

const (
	LanguageEs Language = iota
	LanguageEn
)

// FormatPreferences son las unidades e idioma del usuario.
type FormatPreferences struct {
	Units    Units
	Language Language
}
