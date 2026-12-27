package calendar

import (
	"time"

	"vantare/core/internal/hubhost/localtime"
)

// zoneOf es la zona de un time.Location fijo.
func zoneOf(location *time.Location) localtime.Zone {
	return func(ms int64) int64 {
		_, offset := time.UnixMilli(ms).In(location).Zone()
		return int64(offset) * 1000
	}
}
