// Package adapter exposes the simulator contract used by the runtime.
package adapter

import "vantare/core/internal/domain"

type Adapter = domain.Adapter
type RejectedError = domain.RejectedError

var ErrDisconnected = domain.ErrDisconnected
