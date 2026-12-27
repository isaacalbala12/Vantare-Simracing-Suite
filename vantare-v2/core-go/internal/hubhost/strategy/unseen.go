package strategy

// Un guardado que tarda más del plazo se da por fallido y acaba escribiendo. El
// Hub reconoce por su contenido lo que él mandó escribir y aún no ha visto, para
// no tomarlo por un cambio ajeno.

import (
	"slices"
	"sync"
)

// unseenLimit acota lo recordado: sobra con los últimos intentos.
const unseenLimit = 32

type unseen struct {
	mu   sync.Mutex // la copia que escribe aparte lo comparte con la sesión
	list []string
}

func unseenKey(path string, data []byte) string { return comparable(path) + "|" + hash(data) }

func (u *unseen) add(path string, data []byte) {
	key := unseenKey(path, data)
	u.mu.Lock()
	defer u.mu.Unlock()
	if slices.Contains(u.list, key) {
		return
	}
	if len(u.list) == unseenLimit {
		u.list = slices.Delete(u.list, 0, 1)
	}
	u.list = append(u.list, key)
}

func (u *unseen) has(path string, data []byte) bool {
	key := unseenKey(path, data)
	u.mu.Lock()
	defer u.mu.Unlock()
	return slices.Contains(u.list, key)
}

// seen olvida lo que ya se ha visto en el archivo: desde aquí, encontrarlo de
// nuevo sería cosa de otro.
func (u *unseen) seen(path string, data []byte) {
	if data == nil {
		return
	}
	key := unseenKey(path, data)
	u.mu.Lock()
	defer u.mu.Unlock()
	u.list = slices.DeleteFunc(u.list, func(k string) bool { return k == key })
}

// ownWrite da lo que hay en path si lo mandó escribir el propio Hub; nil si no.
func (s *state) ownWrite(path string) []byte {
	if read := s.readRegular(path); read.data != nil && s.sent.has(path, read.data) {
		return read.data
	}
	return nil
}
