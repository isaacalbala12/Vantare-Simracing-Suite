package domain

// FlagKindTag es la variante de FlagKind.
type FlagKindTag uint8

const (
	FlagKindGreen FlagKindTag = iota
	FlagKindYellow
	FlagKindBlue
	FlagKindRed
	FlagKindWhite
	FlagKindBlack
	FlagKindCheckered
	FlagKindOther
)

// FlagKind es el tipo de bandera. Other lleva el valor original del simulador
// y solo se usa con Tag == FlagKindOther.
type FlagKind struct {
	Tag   FlagKindTag
	Other string
}

// FlagScopeTag es la variante de FlagScope.
type FlagScopeTag uint8

const (
	FlagScopeSession FlagScopeTag = iota
	FlagScopeSector
	FlagScopeCar
)

// FlagScope es el ámbito: Sector (desde 0) o Car según Tag.
type FlagScope struct {
	Tag    FlagScopeTag
	Sector uint8
	Car    CarID
}

// Flag es una bandera activa. El adaptador ordena la lista por relevancia.
type Flag struct {
	Kind  FlagKind
	Scope FlagScope
}

// PenaltyKind es el tipo neutral de sanción.
type PenaltyKind uint8

const (
	PenaltyKindDriveThrough PenaltyKind = iota
	PenaltyKindStopGo
	PenaltyKindDisqualified
)
