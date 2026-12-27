package ipc

// Cuenta del servidor (native-account). Solo Go: el host de Rust no la atiende.

// Estados de CloudResult.
const (
	CloudReady           = "ready"
	CloudNotOffered      = "notOffered"
	CloudFailed          = "failed"
	CloudIncomplete      = "incomplete"
	CloudDeleted         = "deleted"
	CloudUnconfirmed     = "unconfirmed"
	CloudCheckoutPending = "checkoutPending"
	CloudProtected       = "protected"
	CloudMismatch        = "mismatch"
	CloudRateLimited     = "rateLimited"
	CloudForbidden       = "forbidden"
)

// CloudPlan es el plan que dice el servidor.
type CloudPlan struct {
	Kind        string  `json:"kind"`
	Interval    *string `json:"interval"`
	PaidUntilMs *uint64 `json:"paidUntilMs"`
	Renews      bool    `json:"renews"`
	AmountCents *uint64 `json:"amountCents"`
	Currency    *string `json:"currency"`
}

// CloudData son los datos de la cuenta. Nunca se escriben en registros: el tipo
// que la lleva, ServicesReply, se imprime tapado.
type CloudData struct {
	Email    string    `json:"email"`
	Name     *string   `json:"name"`
	Google   bool      `json:"google"`
	Discord  bool      `json:"discord"`
	Password bool      `json:"password"`
	Plan     CloudPlan `json:"plan"`
}

// CloudResult es la respuesta a ver o eliminar la cuenta.
type CloudResult struct {
	State string     `json:"state"`
	Data  *CloudData `json:"data"`
	// SignedOut: tras eliminar, la sesión y la licencia de este PC ya no están.
	SignedOut bool `json:"signed_out"`
}
