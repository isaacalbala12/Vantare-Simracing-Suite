package services

import (
	"crypto/tls"
	"crypto/x509"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"
)

// Ante el servidor es Vantare/<versión>, sin datos del equipo, y por HTTP/1.1
// como con ureq, aunque el servidor ofrezca HTTP/2.
func TestRequestsNameVantareOverHTTP1(t *testing.T) {
	var agent, protocol string
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		agent, protocol = r.UserAgent(), r.Proto
	}))
	server.EnableHTTP2 = true
	server.StartTLS()
	defer server.Close()
	h := NewHTTP()
	defer h.Close()
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())
	transport := h.client.Transport.(*http.Transport)
	transport.TLSClientConfig = &tls.Config{RootCAs: roots}
	u, _ := url.Parse(server.URL)
	if _, err := h.Get(u, "", ""); err != nil {
		t.Fatal(err)
	}
	if agent != "Vantare/"+Version || protocol != "HTTP/1.1" {
		t.Fatal(agent, protocol)
	}
}

// Cada petición tiene 8 s, incluida la espera de las cabeceras.
func TestARequestGivesUpAfterEightSeconds(t *testing.T) {
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	defer server.Close()
	defer close(release)
	h := NewHTTP()
	defer h.Close()
	h.EnableLoopbackForTest()
	u, err := ParseURL(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	start := time.Now()
	go func() {
		_, err := h.Get(u, "", "")
		done <- err
	}()
	select {
	case err := <-done:
		if err != ErrOffline || time.Since(start) < 7*time.Second {
			t.Fatal(err, time.Since(start))
		}
	case <-time.After(11 * time.Second):
		server.CloseClientConnections()
		<-done
		t.Fatal("sigue esperando")
	}
}
