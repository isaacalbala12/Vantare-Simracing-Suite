package engineer

import (
	"encoding/binary"
	"math"
	"time"
)

// La voz se guarda limpia y la radio de boxes se le pone al reproducirla. Es el
// mismo tratamiento que el prototipo en JavaScript con el que se eligió.

// radioTone es cuánto suena a radio, de 0 a 100. Se eligió de oído el
// 31-dic-2026 y se cambia solo aquí. El ruido, en cambio, lo pone el piloto.
const radioTone = 35

const (
	radioOpen  = 0.04 // segundos de canal abierto antes de la voz: un aviso no puede esperar
	radioClose = 0.22 // y después, hasta que se cierra
)

type filterKind int

const (
	highPass filterKind = iota
	lowPass
	peak
)

// biquad filtra en el sitio; db solo cuenta en los de pico.
func biquad(y []float32, rate float64, kind filterKind, f, q, db float64) {
	w := 2 * math.Pi * min(f, rate*0.45) / rate
	c, al := math.Cos(w), math.Sin(w)/(2*q)
	var b0, b1, b2, a0, a1, a2 float64
	switch kind {
	case highPass:
		b0, b1 = (1+c)/2, -(1 + c)
		b2, a0, a1, a2 = b0, 1+al, -2*c, 1-al
	case lowPass:
		b0, b1 = (1-c)/2, 1-c
		b2, a0, a1, a2 = b0, 1+al, -2*c, 1-al
	default:
		a := math.Pow(10, db/40)
		b0, b1, b2 = 1+al*a, -2*c, 1-al*a
		a0, a1, a2 = 1+al/a, -2*c, 1-al/a
	}
	b0, b1, b2, a1, a2 = b0/a0, b1/a0, b2/a0, a1/a0, a2/a0
	var x1, x2, y1, y2 float64
	for i, sample := range y {
		v := float64(sample)
		o := b0*v + b1*x1 + b2*x2 - a1*y1 - a2*y2
		x2, x1, y2, y1 = x1, v, y1, o
		y[i] = float32(o)
	}
}

// normalize deja a 1 el nivel eficaz de lo que se oye: lo que pasa del 5 % del pico.
func normalize(y []float32) {
	var top, energy float64
	for _, v := range y {
		top = max(top, math.Abs(float64(v)))
	}
	n := 0
	for _, v := range y {
		if math.Abs(float64(v)) > top*0.05 {
			energy += float64(v) * float64(v)
			n++
		}
	}
	level := math.Sqrt(energy / float64(max(n, 1)))
	if level == 0 {
		return
	}
	k := 1 / level
	for i := range y {
		y[i] = float32(float64(y[i]) * k)
	}
}

// noiseSource es mulberry32: la misma semilla da el mismo siseo.
type noiseSource uint32

// next devuelve un número en [-1, 1).
func (s *noiseSource) next() float64 {
	*s += 0x6d2b79f5
	t := uint32(*s)
	t = (t ^ t>>15) * (t | 1)
	t ^= t + (t^t>>7)*(t|61)
	return float64(t^t>>14)/2147483648 - 1
}

// radioVoice trata voz mono en [-1, 1]. noise va de 0 a 100; con 0 los huecos
// quedan en silencio, pero sigue sonando a radio. Devuelve una señal más larga:
// la apertura y el cierre del canal.
func radioVoice(x []float32, sampleRate int, noise uint8) []float32 {
	rate := float64(sampleRate)
	a, b := math.Pow(radioTone/100.0, 0.7), float64(min(noise, 100))/100
	between := func(p, q float64) float64 { return p * math.Pow(q/p, a) }
	low, high := between(60, 520), between(10500, 2700)
	band := func(y []float32) {
		biquad(y, rate, highPass, low, 0.54, 0)
		biquad(y, rate, highPass, low, 1.31, 0)
		biquad(y, rate, lowPass, high, 0.54, 0)
		biquad(y, rate, lowPass, high, 1.31, 0)
	}
	open := int(math.Round(rate * radioOpen))
	n := len(x) + open + int(math.Round(rate*radioClose))
	y := make([]float32, n)
	copy(y[open:], x)
	normalize(y)
	band(y)
	biquad(y, rate, peak, 1250, 1.1, 5*a)
	biquad(y, rate, peak, 2150, 1.6, 7*a)
	normalize(y)

	// Control de nivel: aplasta la voz y, en los huecos, levanta el fondo.
	rise, fall := math.Exp(-1/(rate*0.003)), math.Exp(-1/(rate*0.11))
	envelope := make([]float32, n)
	e := 0.0
	for i := range y {
		v := math.Abs(float64(y[i]))
		c := fall
		if v > e {
			c = rise
		}
		e = c*e + (1-c)*v
		envelope[i] = float32(e)
		y[i] = float32(float64(y[i]) * math.Pow(max(e, 0.12)/0.8, -0.65*a))
	}
	// Saturación del micro y del altavoz, con un punto asimétrico.
	gain, bias := 1+5.5*a, 0.18*a
	rest := math.Tanh(bias)
	for i := range y {
		y[i] = float32(math.Tanh(gain*float64(y[i])*0.8+bias) - rest)
	}
	// Radio digital: menos muestras y menos escalones.
	if a > 0.35 {
		m := (a - 0.35) / 0.65
		step, levels := rate/(rate/2*(1-m)+7200*m), math.Pow(2, 9-4.2*m)
		phase, held := 0.0, 0.0
		for i := range y {
			phase++
			if phase >= step {
				phase -= step
				held = math.Floor(float64(y[i])*levels+0.5) / levels
			}
			y[i] = float32(float64(y[i])*(1-0.6*m) + held*0.6*m)
		}
	}
	band(y)
	normalize(y)

	if b > 0 {
		random := noiseSource(7)
		hiss := make([]float32, n)
		slow, crack := 0.0, 0.0
		for i := range hiss {
			slow += (random.next() - slow) * 0.0006
			v := random.next()
			if random.next() > 1-0.00055*b {
				crack = 5 + 5*math.Abs(random.next())
			}
			v += crack * random.next()
			crack *= 0.965
			hiss[i] = float32(v * (1 + 9*slow))
		}
		biquad(hiss, rate, highPass, max(low, 350), 0.7, 0)
		biquad(hiss, rate, lowPass, min(high*1.15, 4200), 0.7, 0)
		biquad(hiss, rate, peak, 2150, 1.2, 4)
		normalize(hiss)
		level := 0.42 * math.Pow(b, 1.25)
		for i := range y {
			m := 1 - 0.55*min(1, float64(envelope[i])/0.6) // el fondo cede cuando habla
			if i > n-int(math.Round(rate*0.13)) {
				m *= 2.1 // cierre del canal
			}
			if start := float64(i) / (rate * 0.03); start < 1 {
				m *= 2.4 - 1.4*start // apertura
			}
			y[i] = float32(float64(y[i]) + float64(hiss[i])*level*m)
		}
	}

	fade := int(math.Round(rate * 0.004))
	top := 0.0
	for i := range y {
		if i < fade {
			y[i] = float32(float64(y[i]) * float64(i) / float64(fade))
		}
		if n-i < fade {
			y[i] = float32(float64(y[i]) * float64(n-i) / float64(fade))
		}
		top = max(top, math.Abs(float64(y[i])))
	}
	volume := 0.17
	if top > 0 {
		volume = min(volume, 0.92/top) // nunca recorta
	}
	for i := range y {
		y[i] = float32(float64(y[i]) * volume)
	}
	return y
}

// radioWav aplica la radio a un WAV ya validado por pcmDuration y devuelve otro,
// más largo, con su duración. En estéreo, la radio es mono en los dos canales.
func radioWav(wav []byte, noise uint8) ([]byte, time.Duration) {
	le := binary.LittleEndian
	channels, rate := int(le.Uint16(wav[22:])), int(le.Uint32(wav[24:]))
	block := channels * 2
	mono := make([]float32, (len(wav)-44)/block)
	for i := range mono {
		sum := 0
		for c := range channels {
			sum += int(int16(le.Uint16(wav[44+i*block+2*c:])))
		}
		mono[i] = float32(float64(sum) / float64(channels) / 32768)
	}
	processed := radioVoice(mono, rate, noise)
	out := make([]byte, 44+len(processed)*block)
	copy(out, wav[:44])
	le.PutUint32(out[4:], uint32(len(out)-8))
	le.PutUint32(out[40:], uint32(len(out)-44))
	for i, v := range processed {
		sample := uint16(int16(math.Floor(float64(v)*32767 + 0.5)))
		for c := range channels {
			le.PutUint16(out[44+i*block+2*c:], sample)
		}
	}
	return out, time.Duration(len(processed)) * time.Second / time.Duration(rate)
}
