package services

// Valores fijados al compilar con -ldflags "-X vantare/core/internal/services.Version=…".
// Ninguno es un secreto y ninguno se lee del entorno en ejecución.
var (
	Version            = "0.0.0"
	Channel            = "" // vacío: canal de desarrollo sin declarar
	SupabaseURL        = ""
	SupabaseAnonKey    = ""
	LicensePublicKeys  = ""
	ClerkIssuer        = ""
	ClerkClientID      = ""
	ClerkRedirect      = ""
	AccountPortalURL   = "" // portal de cuenta de producción
	AccountBridgeURL   = ""
	BillingEnvironment = ""
	PostHogKey         = ""
)
