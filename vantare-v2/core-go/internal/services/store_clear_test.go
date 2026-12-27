package services

import "testing"

type clearStore struct {
	Store
	data []byte
}

func (s *clearStore) Load(string) ([]byte, error) { return s.data, nil }

// Lo descifrado puede llevar tokens: no se queda en memoria tras leerlo.
func TestReadStrictWipesThePlaintext(t *testing.T) {
	for _, text := range []string{`{"token":"secreto"}`, `{"token":"secreto"`} {
		store := &clearStore{data: []byte(text)}
		var into struct {
			Token string `json:"token"`
		}
		if _, damaged, err := ReadStrict(store, "account", &into); err != nil || damaged == (into.Token == "secreto") {
			t.Fatalf("%s: dañado=%v token=%q %v", text, damaged, into.Token, err)
		}
		for _, b := range store.data {
			if b != 0 {
				t.Fatalf("%s: queda %q", text, store.data)
			}
		}
	}
}
