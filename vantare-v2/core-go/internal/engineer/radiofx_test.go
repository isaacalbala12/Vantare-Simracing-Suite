package engineer

import (
	"bytes"
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"vantare/core/internal/ipc"
)

// spokenTone es algo parecido a una voz entre dos silencios de un segundo.
func spokenTone(rate int) []float32 {
	x := make([]float32, 3*rate)
	for i := rate; i < 2*rate; i++ {
		s := float64(i) / float64(rate)
		x[i] = float32(0.3*math.Sin(2*math.Pi*440*s) + 0.2*math.Sin(2*math.Pi*1300*s))
	}
	return x
}

func rms(y []float32, rate int, from, to float64) float64 {
	part := y[int(from*float64(rate)):int(to*float64(rate))]
	sum := 0.0
	for _, v := range part {
		sum += float64(v) * float64(v)
	}
	return math.Sqrt(sum / float64(len(part)))
}

// background es el fondo del hueco anterior a la voz, medido contra la voz.
func background(rate int, effect uint8) float64 {
	y := radioVoice(spokenTone(rate), rate, effect)
	return rms(y, rate, 0.4, 0.9) / rms(y, rate, 1.3, 2)
}

func TestRadioEffectSetsTheBackground(t *testing.T) {
	for _, rate := range []int{16000, 24000, 48000} {
		clean := radioVoice(spokenTone(rate), rate, 0)
		// Sin efecto, ni siseo ni chasquidos en los huecos; la voz sigue oyéndose.
		if gap := rms(clean, rate, 0, 0.9); gap != 0 {
			t.Error(rate, "hay fondo sin efecto", gap)
		}
		if voice := rms(clean, rate, 1.3, 2); voice < 0.05 {
			t.Error(rate, "la voz se pierde", voice)
		}
		before := 0.0
		for _, effect := range []uint8{0, 10, 35, 60, 100} {
			now := background(rate, effect)
			if effect > 0 && now <= before {
				t.Error(rate, effect, "no hay más fondo", before, now)
			}
			before = now
		}
	}
}

// Un «coche a la izquierda» no puede esperar a la radio.
func TestRadioBarelyDelaysTheVoice(t *testing.T) {
	const rate = 24000
	y := radioVoice(spokenTone(rate), rate, 0)
	first := 0
	for first < len(y) && math.Abs(float64(y[first])) < 0.02 {
		first++
	}
	if delay := float64(first)/rate - 1; delay < 0 || delay > 0.05 {
		t.Fatal("la voz tarda de más", delay)
	}
}

func TestRadioNeverClipsNorBreaks(t *testing.T) {
	for _, rate := range []int{16000, 48000} {
		square := make([]float32, rate)
		for i := range square {
			square[i] = float32(1 - 2*(i/40%2))
		}
		for name, x := range map[string][]float32{"voz": spokenTone(rate), "cuadrada": square,
			"silencio": make([]float32, rate), "una muestra": {-1}, "nada": nil} {
			for _, effect := range []uint8{0, 10, 35, 100, 255} {
				for _, v := range radioVoice(x, rate, effect) {
					if f := float64(v); math.IsNaN(f) || math.Abs(f) > 0.9201 {
						t.Fatal(name, rate, effect, f)
					}
				}
			}
		}
	}
}

// dftEnergy devuelve la energía de la señal a una frecuencia dada.
func dftEnergy(y []float32, rate int, freq float64) float64 {
	var re, im float64
	for i, v := range y {
		w := 2 * math.Pi * freq * float64(i) / float64(rate)
		re += float64(v) * math.Cos(w)
		im += float64(v) * math.Sin(w)
	}
	return re*re + im*im
}

// lowBandRatio mide la energía por debajo de 300 Hz frente al total en el tramo
// de voz de un tono con graves y medios (150, 220, 800 y 1500 Hz).
func lowBandRatio(rate int, effect uint8) (lowVsTotal, lowVsMid float64) {
	x := make([]float32, 3*rate)
	for i := rate; i < 2*rate; i++ {
		s := float64(i) / float64(rate)
		x[i] = float32(0.25*math.Sin(2*math.Pi*150*s) + 0.25*math.Sin(2*math.Pi*220*s) +
			0.25*math.Sin(2*math.Pi*800*s) + 0.25*math.Sin(2*math.Pi*1500*s))
	}
	y := radioVoice(x, rate, effect)
	// Ventana entera de 1 s (resolución 1 Hz) centrada en la voz.
	seg := y[int(1.04*float64(rate)):int(2.04*float64(rate))]
	var lowE, totalE float64
	for _, v := range seg {
		totalE += float64(v) * float64(v)
	}
	for f := 1; f < 300; f++ {
		lowE += dftEnergy(seg, rate, float64(f))
	}
	// Parseval para DFT sin normalizar: la energía por muestra es Σ|X[k]|²/N.
	lowE /= float64(len(seg))
	// El ruido apenas aporta en un solo bin de 1 Hz: este cociente aísla el tono.
	return lowE / totalE, dftEnergy(seg, rate, 150) / dftEnergy(seg, rate, 1500)
}

// El deslizador mueve el tono de radio de verdad, no solo el ruido de fondo.
func TestRadioEffectMovesTheTone(t *testing.T) {
	const rate = 16000
	var prevTotal, prevTone float64
	for i, effect := range []uint8{0, 10, 35, 100} {
		ratio, tone := lowBandRatio(rate, effect)
		t.Logf("effect=%d low<300Hz/total=%.4f e150/e1500=%.4f", effect, ratio, tone)
		if i > 0 {
			if ratio >= prevTotal {
				t.Errorf("effect=%d: graves/total no baja (%.4f >= %.4f)", effect, ratio, prevTotal)
			}
			if tone >= prevTone*0.85 {
				t.Errorf("effect=%d: e150/e1500 no baja lo bastante (%.4f >= %.4f*0.85)", effect, tone, prevTone)
			}
		}
		prevTotal, prevTone = ratio, tone
	}
}

func toneWav(rate, channels int, seconds float64) []byte {
	frames := int(seconds * float64(rate))
	b := wavBytes(frames * channels * 2)
	le := binary.LittleEndian
	le.PutUint16(b[22:], uint16(channels))
	le.PutUint32(b[24:], uint32(rate))
	le.PutUint32(b[28:], uint32(rate*channels*2))
	le.PutUint16(b[32:], uint16(channels*2))
	for i := range frames {
		sample := uint16(int16(8000 * math.Sin(float64(i)*2*math.Pi*600/float64(rate))))
		for c := range channels {
			le.PutUint16(b[44+(i*channels+c)*2:], sample)
		}
	}
	return b
}

// El WAV que sale sigue siendo válido y dura lo que dice: el clip más la
// apertura y el cierre del canal. El de entrada no se toca.
func TestRadioWavKeepsTheFormatAndSaysItsDuration(t *testing.T) {
	for _, rate := range []int{16000, 22050, 48000} {
		for _, channels := range []int{1, 2} {
			in := toneWav(rate, channels, 2)
			keep := bytes.Clone(in)
			out, duration := radioWav(in, 30)
			read, err := pcmDuration(out)
			check(t, err)
			if (duration-2260*time.Millisecond).Abs() > time.Millisecond || (read-duration).Abs() > time.Millisecond {
				t.Error(rate, channels, duration, read)
			}
			if !bytes.Equal(in, keep) || !bytes.Equal(out[8:40], in[8:40]) {
				t.Error(rate, channels, "cambia el formato o la entrada")
			}
			if channels == 2 {
				for i := 44; i < len(out); i += 4 {
					if !bytes.Equal(out[i:i+2], out[i+2:i+4]) {
						t.Fatal(rate, "canales distintos", i)
					}
				}
			}
		}
	}
}

// Lo que suena lleva la radio con el ruido pedido y dura lo que dura ahora; el
// TTL del aviso sigue siendo el tope.
func TestPlayedClipCarriesTheRadio(t *testing.T) {
	previous := playMemory
	t.Cleanup(func() { playMemory, sounding = previous, nil })
	playMemory = func([]byte) bool { return true }
	root := t.TempDir()
	for intent, seconds := range map[Intent]float64{FuelOne: 2, CarLeft: 2.9} {
		name, _ := clipName(LocaleEs, intent, 1)
		check(t, os.MkdirAll(filepath.Join(root, "es"), 0o700))
		check(t, os.WriteFile(filepath.Join(root, legacyClipName(name)), toneWav(16000, 1, seconds), 0o600))
	}
	voice, err := newVoice(root)
	check(t, err)
	for _, noise := range []uint8{0, 100} {
		started, err := voice.play(LocaleEs, FuelOne, 1, 100, noise, 0)
		check(t, err)
		want, _ := radioWav(toneWav(16000, 1, 2), noise)
		if !started || !bytes.Equal(sounding, want) || voice.until < 2260*time.Millisecond || voice.until > 4*time.Second {
			t.Fatal(noise, len(sounding), len(want), voice.until)
		}
	}
	// 2,9 s más la radio pasan de los 3 s de «coche a la izquierda»: manda el TTL.
	_, err = voice.play(LocaleEs, CarLeft, 1, 100, 30, 0)
	check(t, err)
	if voice.until != CarLeft.TTL() {
		t.Fatal(voice.until)
	}
}

type effectVoice struct {
	fakeVoice
	effect []uint8
}

func (v *effectVoice) play(l Locale, intent Intent, variant, volume, effect uint8, now time.Duration) (bool, error) {
	v.effect = append(v.effect, effect)
	return v.fakeVoice.play(l, intent, variant, volume, effect, now)
}

// El ajuste llega a la prueba de voz, y cambiarlo se nota en la siguiente.
func TestRadioEffectSettingReachesTheVoice(t *testing.T) {
	r := radio(t, LocaleEs, "fixture")
	voice := &effectVoice{}
	r.voice = voice
	for _, effect := range []uint8{80, 0} {
		configure(t, r, func(c *ipc.EngineerSettings2) { c.Volume, c.Enabled, c.RadioEffect = 100, true, effect })
		if got := r.Preview("fuel.low_1l", 0); got != ipc.PreviewPlayed || voice.effect[len(voice.effect)-1] != effect {
			t.Fatal(got, voice.effect)
		}
	}
}

// Un engineer-2.json sin el campo o con el antiguo radio_noise se lee entero,
// con 10 de efecto de radio, y no vuelve a escribir radio_noise.
func TestSettingsWithoutRadioEffectKeepEverything(t *testing.T) {
	path := filepath.Join(t.TempDir(), "engineer.json")
	path2 := ipc.EngineerSettings2Path(path)
	old := `{"version":2,"enabled":true,"locale":"en","families":{"fuel":false,"flags":true,"pitstops":false,"laps":true},` +
		`"spotter":false,"strategy":false,"volume":40,"mute_key":"f9","restart":3}`
	check(t, os.WriteFile(path2, []byte(old), 0o600))
	d := settingsDocument{path: path, settings: DefaultSettings()}
	now := time.Now()
	next := func() error { now = now.Add(time.Second); return d.poll(now) }
	check(t, next())
	want := ipc.EngineerSettings2{Version: 2, Enabled: true, Locale: "en", Volume: 40, MuteKey: "f9", Restart: 3,
		Families: ipc.EngineerFamilies{Flags: true, Laps: true}, RadioEffect: 10}
	if d.settings != want {
		t.Fatalf("%+v", d.settings)
	}
	// El antiguo radio_noise: 30 se acepta, se ignora y pasa a 10 conservando lo demás.
	check(t, os.WriteFile(path2, []byte(old[:len(old)-1]+`,"radio_noise":30}`), 0o600))
	check(t, next())
	if d.settings != want {
		t.Fatalf("radio_noise antiguo no dio 10: %+v", d.settings)
	}
	if bytes.Contains(settingsJSON(t, d.settings), []byte("radio_noise")) {
		t.Fatal("radio_noise no debe volver a escribirse")
	}
	// Con ambos campos, manda radio_effect.
	check(t, os.WriteFile(path2, []byte(old[:len(old)-1]+`,"radio_noise":30,"radio_effect":45}`), 0o600))
	check(t, next())
	if want45 := want; d.settings != func() ipc.EngineerSettings2 { want45.RadioEffect = 45; return want45 }() {
		t.Fatalf("%+v", d.settings)
	}
	// Un campo desconocido distinto de radio_noise sigue rechazándose.
	check(t, os.WriteFile(path2, []byte(old[:len(old)-1]+`,"radio_noise":30,"future":1}`), 0o600))
	if next() == nil {
		t.Error("aceptó campo desconocido junto a radio_noise")
	}
	for _, effect := range []string{"0", "100"} {
		check(t, os.WriteFile(path2, []byte(old[:len(old)-1]+`,"radio_effect":`+effect+`}`), 0o600))
		check(t, next())
	}
	want.RadioEffect = 100
	if d.settings != want {
		t.Fatalf("%+v", d.settings)
	}
	for _, bad := range []string{"101", "400", "-1", "null", `"10"`} {
		check(t, os.WriteFile(path2, []byte(old[:len(old)-1]+`,"radio_effect":`+bad+`}`), 0o600))
		if next() == nil || d.settings != want {
			t.Error("aceptado", bad, d.settings.RadioEffect)
		}
	}
	// Quitar el campo vuelve a 10, no al último valor leído.
	check(t, os.WriteFile(path2, []byte(old), 0o600))
	check(t, next())
	if d.settings.RadioEffect != 10 || DefaultSettings().RadioEffect != 10 {
		t.Fatal(d.settings.RadioEffect, DefaultSettings().RadioEffect)
	}
}

func BenchmarkRadioThreeSeconds48k(b *testing.B) {
	wav := toneWav(48000, 1, 3)
	for b.Loop() {
		radioWav(wav, 100)
	}
}
