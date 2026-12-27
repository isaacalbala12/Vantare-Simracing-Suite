package services

import (
	"bytes"
	"compress/gzip"
	"net/http"
	"testing"
)

// Las respuestas viajan comprimidas y el tope cuenta lo ya descomprimido.
func TestCompressedResponsesKeepTheLimit(t *testing.T) {
	size := ResponseLimit
	h, base := local(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Accept-Encoding") != "gzip" {
			t.Errorf("Accept-Encoding = %q", r.Header.Get("Accept-Encoding"))
		}
		w.Header().Set("Content-Encoding", "gzip")
		z := gzip.NewWriter(w)
		_, _ = z.Write(bytes.Repeat([]byte("a"), size))
		_ = z.Close()
	})
	if response, err := h.Get(base, "", ""); err != nil || len(response.Body) != size {
		t.Fatal(response, err)
	}
	size++
	if _, err := h.Get(base, "", ""); err != ErrTooLarge {
		t.Fatal(err)
	}
}
