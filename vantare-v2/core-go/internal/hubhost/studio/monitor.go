package studio

import "slices"

const monitorLimit = 64

// Monitor es un monitor en las unidades lógicas de los overlays.
type Monitor struct {
	X, Y, Width, Height float64
	Primary             bool
}

// monitorFrom convierte un rectángulo físico; false si no es utilizable.
func monitorFrom(left, top, right, bottom int32, dpi uint32, primary bool) (Monitor, bool) {
	if dpi == 0 || right <= left || bottom <= top {
		return Monitor{}, false
	}
	scale := float64(dpi) / 96
	return Monitor{
		float64(left) / scale, float64(top) / scale,
		(float64(right) - float64(left)) / scale, (float64(bottom) - float64(top)) / scale, primary,
	}, true
}

type position struct {
	at      pair
	visible bool
}

// chooseMonitor: el del primer overlay visible que caiga en alguno; si no, el
// principal; si no, el primero.
func chooseMonitor(monitors []Monitor, positions []position) (Monitor, bool) {
	for _, p := range positions {
		if !p.visible {
			continue
		}
		i := slices.IndexFunc(monitors, func(m Monitor) bool {
			return p.at.x >= m.X && p.at.x < m.X+m.Width && p.at.y >= m.Y && p.at.y < m.Y+m.Height
		})
		if i >= 0 {
			return monitors[i], true
		}
	}
	if i := slices.IndexFunc(monitors, func(m Monitor) bool { return m.Primary }); i >= 0 {
		return monitors[i], true
	}
	if len(monitors) > 0 {
		return monitors[0], true
	}
	return Monitor{}, false
}
