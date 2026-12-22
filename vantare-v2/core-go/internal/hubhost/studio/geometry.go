package studio

import (
	"math"
	"slices"
)

type pair struct{ x, y float64 }

type rect struct{ x, y, w, h float64 }

func finite(p pair) bool {
	return !math.IsNaN(p.x) && !math.IsNaN(p.y) && !math.IsInf(p.x, 0) && !math.IsInf(p.y, 0)
}

func positive(p pair) bool { return finite(p) && p.x > 0 && p.y > 0 }

func near(a, b float64) bool { return math.Abs(a-b) <= 1e-7 }

// sameSize: las medidas del pintor vuelven redondeadas a f32; medio épsilon
// relativo lo cubre sin tragarse un cambio real.
func sameSize(a, b float64) bool {
	return near(a, b) || math.Abs(a-b) <= math.Max(math.Abs(a), math.Abs(b))*0x1p-23/2
}

func clamp(v, low, high float64) float64 { return math.Min(math.Max(v, low), high) }

// boundedSize acota un cambio de tamaño; con la proporción bloqueada manda el
// lado que más cambió.
func boundedSize(previous, requested pair, locked bool) (pair, bool) {
	if !positive(previous) || !finite(requested) {
		return pair{}, false
	}
	if !locked {
		return pair{clamp(requested.x, minWidth, maxWidth), clamp(requested.y, minHeight, maxHeight)}, true
	}
	aspect := clamp(previous.x/previous.y, minWidth/maxHeight, maxWidth/minHeight)
	byWidth := math.Abs((requested.x-previous.x)/previous.x) >= math.Abs((requested.y-previous.y)/previous.y)
	low, high := math.Max(minWidth, minHeight*aspect), math.Min(maxWidth, maxHeight*aspect)
	if math.IsNaN(aspect) || math.IsInf(aspect, 0) || low > high {
		return pair{}, false
	}
	width := requested.x
	if !byWidth {
		width = requested.y * aspect
	}
	width = clamp(width, low, high)
	return pair{width, width / aspect}, true
}

func anchor(size, canvas pair, column, row uint8) (pair, bool) {
	if column > 2 || row > 2 || !positive(size) || !positive(canvas) {
		return pair{}, false
	}
	return pair{(canvas.x - size.x) * float64(column) / 2, (canvas.y - size.y) * float64(row) / 2}, true
}

// freeSpot busca el primer hueco a 12 px de los demás; sin hueco, el centro.
func freeSpot(canvas, size pair, taken []rect) (pair, bool) {
	inside := func(v float64) bool { return v >= 64 && v <= SizeLimit }
	if !positive(canvas) || !positive(size) || !inside(canvas.x) || !inside(canvas.y) ||
		slices.ContainsFunc(taken, func(r rect) bool {
			return !finite(pair{r.x, r.y}) || !positive(pair{r.w, r.h})
		}) {
		return pair{}, false
	}
	const gap = 12.0
	margin, step := canvas.x*0.02, canvas.x*0.01
	for y := margin; y+size.y <= canvas.y-margin; y += step {
		for x := margin; x+size.x <= canvas.x-margin; x += step {
			if !slices.ContainsFunc(taken, func(r rect) bool {
				return x < r.x+r.w+gap && x+size.x+gap > r.x && y < r.y+r.h+gap && y+size.y+gap > r.y
			}) {
				return pair{x, y}, true
			}
		}
	}
	return pair{math.Max(canvas.x-size.x, 0) / 2, math.Max(canvas.y-size.y, 0) / 2}, true
}
