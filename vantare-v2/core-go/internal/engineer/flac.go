package engineer

import (
	"bytes"
	"crypto/md5"
	"encoding/binary"
	"time"
)

const flacHeader = 42 // firma, cabecera del bloque y STREAMINFO

var errBadFLAC = clipError{"InvalidData", "FLAC inválido: se requiere mono PCM16, 16–48 kHz, máximo 8 s, con longitud y MD5"}

type flacInfo struct {
	rate, samples, minBlock, maxBlock int
}

func readFLACInfo(b []byte) (flacInfo, error) {
	if len(b) < flacHeader || string(b[:4]) != "fLaC" ||
		binary.BigEndian.Uint32(b[4:8])&0x7fffffff != 34 {
		return flacInfo{}, errBadFLAC
	}
	x := binary.BigEndian.Uint64(b[18:26])
	rate, samples := int(x>>44), x&((1<<36)-1)
	minBlock, maxBlock := int(binary.BigEndian.Uint16(b[8:])), int(binary.BigEndian.Uint16(b[10:]))
	if rate < 16000 || rate > 48000 || (x>>36)&255 != 15 ||
		samples == 0 || samples > uint64(rate)*uint64(maxClip/time.Second) ||
		minBlock < 16 || maxBlock < minBlock || [md5.Size]byte(b[26:42]) == [md5.Size]byte{} {
		return flacInfo{}, errBadFLAC
	}
	return flacInfo{rate, int(samples), minBlock, maxBlock}, nil
}

func (s flacInfo) duration() time.Duration {
	return time.Second * time.Duration(s.samples) / time.Duration(s.rate)
}

func flacToWAV(b []byte) ([]byte, time.Duration, error) {
	s, err := readFLACInfo(b)
	if err != nil || len(b) > maxClipBytes {
		return nil, 0, errBadFLAC
	}
	at := flacHeader
	for last := b[4]&128 != 0; !last; {
		if len(b)-at < 4 || b[at]&127 == 0 || b[at]&127 > 6 {
			return nil, 0, errBadFLAC
		}
		n := int(binary.BigEndian.Uint32(b[at:]) & 0xffffff)
		last = b[at]&128 != 0
		at += 4
		if n > len(b)-at {
			return nil, 0, errBadFLAC
		}
		at += n
	}
	wav := make([]byte, wavHeader+s.samples*2)
	pcm := wav[wavHeader:]
	var variable bool
	for sample, frame := 0, 0; sample < s.samples; frame++ {
		r := flacBits{data: b[at:]}
		n, number, bySample := r.frameHeader(s)
		if r.bad || n > s.samples-sample || (n < s.minBlock && n != s.samples-sample) ||
			(frame != 0 && bySample != variable) {
			return nil, 0, errBadFLAC
		}
		variable = bySample
		if variable && number != uint64(sample) || !variable && number != uint64(frame) {
			return nil, 0, errBadFLAC
		}
		if !variable && n != s.maxBlock && n != s.samples-sample {
			return nil, 0, errBadFLAC
		}
		r.subframe(pcm[2*sample : 2*(sample+n)])
		padding := uint((8 - r.pos%8) % 8)
		if r.read(padding) != 0 {
			return nil, 0, errBadFLAC
		}
		end := r.pos / 8
		if r.bad || len(r.data)-end < 2 ||
			flacCRC16(r.data[:end]) != binary.BigEndian.Uint16(r.data[end:]) {
			return nil, 0, errBadFLAC
		}
		at += end + 2
		sample += n
	}
	sum := md5.Sum(pcm) // FLAC firma muestras PCM little-endian, sin cabecera.
	if at != len(b) || !bytes.Equal(sum[:], b[26:42]) {
		return nil, 0, errBadFLAC
	}
	le := binary.LittleEndian
	copy(wav, "RIFF")
	le.PutUint32(wav[4:], uint32(len(wav)-8))
	copy(wav[8:], "WAVEfmt ")
	le.PutUint32(wav[16:], 16)
	le.PutUint16(wav[20:], 1)
	le.PutUint16(wav[22:], 1)
	le.PutUint32(wav[24:], uint32(s.rate))
	le.PutUint32(wav[28:], uint32(s.rate*2))
	le.PutUint16(wav[32:], 2)
	le.PutUint16(wav[34:], 16)
	copy(wav[36:], "data")
	le.PutUint32(wav[40:], uint32(len(pcm)))
	return wav, s.duration(), nil
}

type flacBits struct {
	data []byte
	pos  int
	bad  bool
}

func (r *flacBits) read(n uint) uint32 {
	if r.bad || int(n) > len(r.data)*8-r.pos {
		r.bad = true
		return 0
	}
	var v uint32
	for n > 0 {
		left := uint(8 - r.pos%8)
		take := min(n, left)
		v = v<<take | uint32(r.data[r.pos/8]>>(left-take))&((1<<take)-1)
		r.pos += int(take)
		n -= take
	}
	return v
}

func (r *flacBits) signed(n uint) int64 {
	if n == 0 {
		return 0
	}
	return int64(int32(r.read(n)<<(32-n)) >> (32 - n))
}

func (r *flacBits) unary(limit uint32) uint32 {
	for n := uint32(0); !r.bad && n <= limit; n++ {
		if r.read(1) == 1 {
			return n
		}
		if n == limit {
			break
		}
	}
	r.bad = true
	return 0
}

// FLAC codifica el número de trama o muestra como UTF-8 extendido (hasta 36 bits).
func (r *flacBits) frameNumber() uint64 {
	first := r.read(8)
	if first < 128 {
		return uint64(first)
	}
	n := uint(0)
	for mask := uint32(128); first&mask != 0; mask >>= 1 {
		n++
	}
	if n < 2 || n > 7 {
		r.bad = true
		return 0
	}
	value := uint64(first & ((1 << (7 - n)) - 1))
	for i := uint(1); i < n; i++ {
		next := r.read(8)
		if next>>6 != 2 {
			r.bad = true
			return 0
		}
		value = value<<6 | uint64(next&63)
	}
	minBits := [...]uint{0, 0, 7, 11, 16, 21, 26, 31}
	if value < 1<<minBits[n] {
		r.bad = true
	}
	return value
}

func (r *flacBits) frameHeader(s flacInfo) (int, uint64, bool) {
	sync := r.read(16)
	block, rateCode, format := r.read(4), r.read(4), r.read(8)
	if sync&0xfffe != 0xfff8 || format != 0 && format != 8 || block == 0 || rateCode == 15 {
		r.bad = true
		return 0, 0, false
	}
	number := r.frameNumber()
	var n int
	switch {
	case block == 1:
		n = 192
	case block <= 5:
		n = 576 << (block - 2)
	case block == 6:
		n = int(r.read(8)) + 1
	case block == 7:
		n = int(r.read(16)) + 1
	default:
		n = 256 << (block - 8)
	}
	rate := [...]int{0, 88200, 176400, 192000, 8000, 16000, 22050, 24000, 32000, 44100, 48000, 96000}
	hz := s.rate
	switch rateCode {
	case 0:
	case 12:
		hz = int(r.read(8)) * 1000
	case 13:
		hz = int(r.read(16))
	case 14:
		hz = int(r.read(16)) * 10
	default:
		hz = rate[rateCode]
	}
	end := r.pos / 8
	want := byte(r.read(8))
	if n > s.maxBlock || hz != s.rate || flacCRC8(r.data[:end]) != want {
		r.bad = true
	}
	return n, number, sync&1 != 0
}

type flacPredictor struct {
	pcm   []byte
	width uint
	waste uint
	shift int64
	coeff [32]int64
	order int
}

func (p *flacPredictor) put(i int, x int64) bool {
	bound := int64(1) << (p.width - 1)
	if x < -bound || x >= bound {
		return false
	}
	binary.LittleEndian.PutUint16(p.pcm[2*i:], uint16(x<<p.waste))
	return true
}

func (p *flacPredictor) predict(i int) int64 {
	var sum int64
	for j, c := range p.coeff[:p.order] {
		x := int16(binary.LittleEndian.Uint16(p.pcm[2*(i-j-1):]))
		sum += c * int64(x>>p.waste)
	}
	return sum >> p.shift
}

func (r *flacBits) subframe(pcm []byte) {
	header := r.read(8)
	if header >= 128 {
		r.bad = true
		return
	}
	p := flacPredictor{pcm: pcm, width: 16}
	if header&1 != 0 {
		p.waste = uint(r.unary(14)) + 1
		p.width -= p.waste
	}
	n, kind := len(pcm)/2, header>>1
	switch {
	case kind == 0:
		x := r.signed(p.width)
		for i := 0; i < n && !r.bad; i++ {
			p.put(i, x)
		}
		return
	case kind == 1:
		for i := 0; i < n && !r.bad; i++ {
			p.put(i, r.signed(p.width))
		}
		return
	case kind >= 8 && kind <= 12:
		p.order = int(kind - 8)
		fixed := [...][4]int64{{}, {1}, {2, -1}, {3, -3, 1}, {4, -6, 4, -1}}
		copy(p.coeff[:], fixed[p.order][:])
	case kind >= 32:
		p.order = int(kind - 31)
	default:
		r.bad = true
		return
	}
	if p.order > n {
		r.bad = true
		return
	}
	for i := 0; i < p.order; i++ {
		p.put(i, r.signed(p.width))
	}
	if kind >= 32 {
		precision := uint(r.read(4)) + 1
		p.shift = r.signed(5)
		if precision == 16 || p.shift < 0 {
			r.bad = true
			return
		}
		for i := 0; i < p.order; i++ {
			p.coeff[i] = r.signed(precision)
		}
	}
	r.residual(&p, n)
}

func (r *flacBits) residual(p *flacPredictor, n int) {
	method := r.read(2)
	parts := 1 << r.read(4)
	count := n / parts
	if method > 1 || n%parts != 0 || count < p.order || count == 0 {
		r.bad = true
		return
	}
	width := uint(4 + method)
	escape := uint32(1<<width) - 1
	sample := p.order
	for part := 0; part < parts && !r.bad; part++ {
		k := r.read(width)
		raw := uint(0)
		if k == escape {
			raw = uint(r.read(5))
		}
		for end := (part + 1) * count; sample < end && !r.bad; sample++ {
			var delta int64
			if k == escape {
				delta = r.signed(raw)
			} else {
				u := r.unary(^uint32(0)>>k)<<k | r.read(uint(k))
				delta = int64(u>>1) ^ -int64(u&1)
			}
			if !p.put(sample, p.predict(sample)+delta) {
				r.bad = true
			}
		}
	}
}

func flacCRC8(b []byte) byte {
	var crc byte
	for _, v := range b {
		crc ^= v
		for range 8 {
			crc = crc<<1 ^ (0-(crc>>7))&0x07
		}
	}
	return crc
}

func flacCRC16(b []byte) uint16 {
	var crc uint16
	for _, v := range b {
		crc ^= uint16(v) << 8
		for range 8 {
			crc = crc<<1 ^ (0-(crc>>15))&0x8005
		}
	}
	return crc
}
