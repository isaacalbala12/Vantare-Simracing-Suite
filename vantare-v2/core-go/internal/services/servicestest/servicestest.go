// Package servicestest es el apoyo de pruebas de los servicios: un servidor
// local con respuestas guionizadas y un almacén en memoria.
package servicestest

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"

	"vantare/core/internal/jsonx"
	"vantare/core/internal/services"
)

// Reply es una respuesta del guion: estado y cuerpo. Es un array para que las
// pruebas la escriban corta sin que vet exija nombres de campo.
type Reply [2]any

// Received es lo que llegó.
type Received struct {
	Method, URI, Body string
	Header            http.Header
}

// Server contesta en orden; una petición de más recibe 500 y queda anotada.
type Server struct {
	Base *url.URL
	// Client, si no está vacío, rota el Authorization de la FAPI nativa.
	Client string
	// Date fija la cabecera Date.
	Date string

	mu       sync.Mutex
	replies  []Reply
	requests []Received
	rotation int
}

// Start abre el servidor y lo cierra al acabar la prueba.
func Start(t *testing.T, replies ...Reply) *Server {
	t.Helper()
	s := &Server{replies: replies}
	server := httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(server.Close)
	base, err := services.ParseURL(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	s.Base = base
	return s
}

// Script añade respuestas cuando dependen de la URL base.
func (s *Server) Script(replies ...Reply) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.replies = append(s.replies, replies...)
}

// URL resuelve una ruta contra la base.
func (s *Server) URL(path string) string { return s.Base.String() + path }

// Requests son las peticiones recibidas hasta ahora.
func (s *Server) Requests() []Received {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.requests)
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	s.mu.Lock()
	defer s.mu.Unlock()
	s.requests = append(s.requests, Received{r.Method, r.RequestURI, string(body), r.Header.Clone()})
	reply := Reply{500, "{}"}
	if len(s.replies) > 0 {
		reply, s.replies = s.replies[0], s.replies[1:]
	}
	if s.Client != "" {
		if r.Method == "POST" && strings.HasPrefix(r.URL.Path, "/v1/") {
			s.rotation++
		}
		w.Header().Set("Authorization", fmt.Sprintf("%s-%d", s.Client, s.rotation))
	}
	// Sin Date salvo que la prueba la fije: net/http la pondría sola.
	w.Header()["Date"] = nil
	if s.Date != "" {
		w.Header().Set("Date", s.Date)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(reply[0].(int))
	io.WriteString(w, reply[1].(string))
}

// HTTP es un cliente que admite el servidor local.
func HTTP(t *testing.T) *services.Http {
	h := services.NewHTTP()
	h.EnableLoopbackForTest()
	t.Cleanup(h.Close)
	return h
}

// Store es el almacén en memoria. Fail hace fallar la escritura de un nombre.
type Store struct {
	Docs  map[string][]byte
	Aside map[string][]byte
	Fail  map[string]bool
}

// NewStore está vacío.
func NewStore() *Store {
	return &Store{map[string][]byte{}, map[string][]byte{}, map[string]bool{}}
}

func (s *Store) Load(name string) ([]byte, error) {
	data, ok := s.Docs[name]
	if !ok {
		return nil, services.ErrNotFound
	}
	return slices.Clone(data), nil
}

func (s *Store) Save(name string, value any) error {
	data, err := jsonx.Marshal(value)
	if err != nil || s.Fail[name] {
		return services.ErrStorage
	}
	s.Docs[name] = data
	return nil
}

func (s *Store) Remove(name string) error {
	delete(s.Docs, name)
	return nil
}

func (s *Store) QuarantineDated(name string, atMillis uint64) error {
	data, ok := s.Docs[name]
	if !ok {
		return services.ErrStorage
	}
	s.Aside[fmt.Sprintf("%s-%d-%d", name, atMillis, len(s.Aside))] = data
	delete(s.Docs, name)
	return nil
}

func (s *Store) owned(name string, docs map[string][]byte) []string {
	var keys []string
	for key := range docs {
		if key == name || strings.HasPrefix(key, name+"-") && !strings.HasPrefix(key, name+"-profile") {
			keys = append(keys, key)
		}
	}
	slices.Sort(keys)
	return keys
}

func (s *Store) RetireSession(revoke func([]byte) error) error {
	for _, docs := range []map[string][]byte{s.Docs, s.Aside} {
		for _, key := range s.owned("account", docs) {
			if err := revoke(docs[key]); err != nil {
				return err
			}
			delete(docs, key)
		}
	}
	return nil
}

func (s *Store) RetireCache(name string) error {
	delete(s.Docs, name)
	for key := range s.Aside {
		if strings.HasPrefix(key, name+"-") {
			delete(s.Aside, key)
		}
	}
	return nil
}

func (s *Store) Close() error { return nil }

// IsErr comprueba un fallo cerrado.
func IsErr(t *testing.T, got error, want error) {
	t.Helper()
	if !errors.Is(got, want) {
		t.Fatalf("error = %v, se esperaba %v", got, want)
	}
}
