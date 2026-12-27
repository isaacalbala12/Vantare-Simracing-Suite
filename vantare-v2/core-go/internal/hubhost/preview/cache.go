package preview

import (
	"crypto/sha256"
	"encoding/binary"
	"slices"
)

// Las fotos hechas se guardan mientras viva el Hub: con los mismos ajustes y
// datos salen iguales, y otra versión de Vantare es otro proceso.
const (
	cacheImages = 48
	cacheBytes  = 8 * 1024 * 1024
)

type photoKey [sha256.Size]byte

func keyOf(job Job) photoKey {
	h := sha256.New()
	add := func(b []byte) {
		h.Write(binary.LittleEndian.AppendUint64(nil, uint64(len(b))))
		h.Write(b)
	}
	add([]byte(job.Kind))
	add([]byte(job.Scale))
	add(job.Settings)
	for _, s := range job.Snapshots {
		add(s)
	}
	return photoKey(h.Sum(nil))
}

type cached struct {
	key photoKey
	img Image
}

// cache, de la usada hace más tiempo a la más reciente.
type cache []cached

func (c *cache) get(key photoKey) (Image, bool) {
	i := slices.IndexFunc(*c, func(e cached) bool { return e.key == key })
	if i < 0 {
		return Image{}, false
	}
	e := (*c)[i]
	*c = append(slices.Delete(*c, i, i+1), e)
	return e.img, true
}

func (c *cache) put(key photoKey, img Image) {
	if _, ok := c.get(key); ok {
		return
	}
	*c = append(*c, cached{key, img})
	size := 0
	for _, e := range *c {
		size += len(e.img.PNGBase64)
	}
	drop := 0
	for ; len(*c)-drop > cacheImages || size > cacheBytes; drop++ {
		size -= len((*c)[drop].img.PNGBase64)
	}
	*c = slices.Delete(*c, 0, drop)
}
