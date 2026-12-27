package flows

import (
	"time"
)

// FixedCloseLimits es el mismo margen para todo el cierre, avance o no.
func FixedCloseLimits(timeout time.Duration) CloseLimits {
	return CloseLimits{Stall: timeout, Cap: timeout}
}
