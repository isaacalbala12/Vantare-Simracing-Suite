package updates

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"vantare/core/internal/jsonx"
)

const listPath = "/repos/" + repository + "/releases"

func assetPath(version, name string) string {
	return "/" + repository + "/releases/download/" + tagPrefix + version + "/" + name
}

func hubOffer(version string, pkg []byte) Offer {
	sum := sha256.Sum256(pkg)
	return Offer{
		Schema: 2, Product: "vantare-hub", Channel: "beta", Version: version,
		URL: releaseBase + tagPrefix + version + "/" + packageName, SHA256: hex.EncodeToString(sum[:]),
		Notes: "Actualización para José", CompressedBytes: uint64(len(pkg)), ExpandedBytes: expandedLimit,
	}
}

func encode(t *testing.T, value any) []byte {
	t.Helper()
	raw, err := jsonx.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func envelope(t *testing.T, key ed25519.PrivateKey, payload []byte) []byte {
	t.Helper()
	return encode(t, map[string]string{
		"payload":   base64.StdEncoding.EncodeToString(payload),
		"signature": base64.StdEncoding.EncodeToString(ed25519.Sign(key, payload)),
	})
}

// authority sustituye en la prueba a la clave compilada por una efímera.
func authority(t *testing.T) (func([]byte) ([]byte, error), ed25519.PrivateKey) {
	t.Helper()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return func(raw []byte) ([]byte, error) {
		var signed struct{ Payload, Signature []byte }
		if err := json.Unmarshal(raw, &signed); err != nil {
			return nil, err
		}
		if !ed25519.Verify(public, signed.Payload, signed.Signature) {
			return nil, errors.New("firma inválida")
		}
		return signed.Payload, nil
	}, private
}

// qaSigned es la oferta firmada con la semilla pública TEST de Rust ([42; 32]).
func qaSigned(t *testing.T, offer Offer) []byte {
	t.Helper()
	return envelope(t, ed25519.NewKeyFromSeed(bytes.Repeat([]byte{42}, 32)), encode(t, offer))
}

// server es un GitHub de mentira con TLS en 127.0.0.1.
type server struct {
	*httptest.Server
	mu     sync.Mutex
	routes map[string]http.HandlerFunc
	seen   []string
	agents []string
}

func newServer(t *testing.T) *server {
	s := &server{routes: map[string]http.HandlerFunc{}}
	s.Server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.seen = append(s.seen, r.URL.Path)
		s.agents = append(s.agents, r.UserAgent())
		handler := s.routes[r.URL.Path]
		s.mu.Unlock()
		if handler == nil {
			http.NotFound(w, r)
			return
		}
		handler(w, r)
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *server) body(path string, raw []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.routes[path] = func(w http.ResponseWriter, _ *http.Request) { w.Write(raw) }
}

func (s *server) requests() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	seen := slices.Clone(s.seen)
	s.seen = nil
	return seen
}

type redirected struct {
	host string
	next http.RoundTripper
}

// RoundTrip lleva GitHub al servidor de prueba sin cambiar esquema ni ruta.
func (r redirected) RoundTrip(request *http.Request) (*http.Response, error) {
	if h := request.URL.Host; h == "github.com" || h == "api.github.com" {
		request = request.Clone(request.Context())
		request.URL.Host, request.Host = r.host, ""
	}
	return r.next.RoundTrip(request)
}

func (s *server) feed(verify func([]byte) ([]byte, error)) Feed {
	address, _ := url.Parse(s.URL)
	return newFeed(verify, redirected{address.Host, s.Client().Transport})
}

// publish anuncia releases y sirve la oferta firmada y el ZIP de offer.
func (s *server) publish(t *testing.T, key ed25519.PrivateKey, offer Offer, pkg []byte, releases ...string) {
	t.Helper()
	list := []map[string]any{}
	for _, version := range releases {
		list = append(list, map[string]any{"draft": false, "tag_name": tagPrefix + version})
	}
	s.body(listPath, encode(t, list))
	s.body(assetPath(offer.Version, manifestName), envelope(t, key, encode(t, offer)))
	s.body(assetPath(offer.Version, packageName), pkg)
}

func requireNoFiles(t *testing.T, directory string) {
	t.Helper()
	entries, err := os.ReadDir(directory)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("staging con restos: %v", entries)
	}
}

func requireAbsent(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("existe %s: %v", path, err)
	}
}

// signed_bounds_accept_exact_and_reject_one_more_or_zero_without_large_payloads
func TestSignedBounds(t *testing.T) {
	valid := hubOffer("0.0.990", []byte("zip"))
	valid.CompressedBytes = zipLimit
	if err := valid.validate(); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		compressed, expanded uint64
		setup                bool
	}{
		{zipLimit + 1, expandedLimit, true}, {zipLimit, expandedLimit + 1, true}, {0, 1, false}, {1, 0, false},
	} {
		bad := valid
		bad.CompressedBytes, bad.ExpandedBytes = tc.compressed, tc.expanded
		if err := bad.validate(); err == nil || errors.Is(err, ErrSetupRequired) != tc.setup {
			t.Errorf("%+v: %v", tc, err)
		}
	}
}

// schema_product_namespace_and_fields_are_closed y feed_version_is_closed_and_numeric
func TestOfferContractIsClosed(t *testing.T) {
	offer := hubOffer("0.0.990", []byte("zip"))
	if _, err := decodeOffer(encode(t, offer)); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*Offer){
		"schema":    func(o *Offer) { o.Schema = 1 },
		"product":   func(o *Offer) { o.Product = "vantare-native" },
		"channel":   func(o *Offer) { o.Channel = "nightly" },
		"version":   func(o *Offer) { o.Version = "01.0.990" },
		"padded":    func(o *Offer) { o.Version = "01.0.990"; o.URL = strings.Replace(o.URL, "0.0.990", "01.0.990", 1) },
		"url":       func(o *Offer) { o.URL = "https://example.invalid/x.zip" },
		"legacy":    func(o *Offer) { o.URL = strings.Replace(o.URL, "hub-beta-v", "native-beta-v", 1) },
		"sha short": func(o *Offer) { o.SHA256 = "f" },
		"sha upper": func(o *Offer) { o.SHA256 = strings.Repeat("Z", 64) },
		"notes":     func(o *Offer) { o.Notes = strings.Repeat("x", 8193) },
	} {
		bad := offer
		change(&bad)
		if bad.validate() == nil {
			t.Errorf("aceptó %s", name)
		}
	}
	var fields map[string]any
	if err := json.Unmarshal(encode(t, offer), &fields); err != nil {
		t.Fatal(err)
	}
	for field, bad := range map[string]any{
		"surprise": true, "Schema": 2, "notes": nil, "schema": 1.5, "compressed_bytes": -1, "expanded_bytes": 1.5,
	} {
		changed := maps.Clone(fields)
		changed[field] = bad
		if _, err := decodeOffer(encode(t, changed)); err == nil {
			t.Errorf("aceptó %s=%v", field, bad)
		}
	}
	for field := range fields {
		changed := maps.Clone(fields)
		delete(changed, field)
		if _, err := decodeOffer(encode(t, changed)); err == nil {
			t.Errorf("aceptó sin %s", field)
		}
	}
	repeated := append([]byte(`{"schema":2,`), encode(t, offer)[1:]...)
	if _, err := decodeOffer(repeated); err == nil {
		t.Error("aceptó un campo repetido")
	}
	for _, invalid := range []string{"", "1.2", "01.2.3", "1.2.3.4", "1.2.3-x", "65536.0.0", "1.+2.3", "1.2. 3"} {
		if _, err := ParseVersion(invalid); err == nil {
			t.Errorf("aceptó versión %q", invalid)
		}
	}
	if v, err := ParseVersion("0.0.988"); err != nil || v != (Version{0, 0, 988}) {
		t.Errorf("%v %v", v, err)
	}
}

// distribution_client_rejects_a_valid_qa_signed_hub_offer,
// distribution_feed_skips_a_qa_signed_offer_without_download_or_staging y
// hub_qa_signature_never_changes_the_legacy_authority
func TestDistributionRejectsTestSignature(t *testing.T) {
	pkg := []byte("zip")
	offer := hubOffer("0.0.990", pkg)
	if _, err := NewFeed().Verify(qaSigned(t, offer)); err == nil {
		t.Fatal("aceptó la clave TEST")
	}
	s := newServer(t)
	s.publish(t, ed25519.NewKeyFromSeed(bytes.Repeat([]byte{42}, 32)), offer, pkg, "0.0.990")
	staging := filepath.Join(t.TempDir(), "staging")
	found, err := s.feed(NewFeed().verify).Check(context.Background(), "0.0.989", staging, "")
	if err != nil || found != nil {
		t.Fatalf("%v %v", found, err)
	}
	if got := s.requests(); !slices.Equal(got, []string{listPath, assetPath("0.0.990", manifestName)}) {
		t.Fatal(got)
	}
	requireAbsent(t, staging)
}

// isolated_authority_accepts_qa_signature_and_rejects_modified_payload
func TestOtherAuthorityAndModifiedPayloadAreRejected(t *testing.T) {
	verify, key := authority(t)
	other, _ := authority(t)
	offer := hubOffer("0.0.990", []byte("zip"))
	signed := envelope(t, key, encode(t, offer))
	feed := Feed{verify: verify}
	if _, err := feed.Verify(signed); err != nil {
		t.Fatal(err)
	}
	if _, err := (Feed{verify: other}).Verify(signed); err == nil {
		t.Fatal("aceptó otra autoridad")
	}
	offer.Notes = "changed"
	var changed map[string]string
	if err := json.Unmarshal(signed, &changed); err != nil {
		t.Fatal(err)
	}
	changed["payload"] = base64.StdEncoding.EncodeToString(encode(t, offer))
	if _, err := feed.Verify(encode(t, changed)); err == nil {
		t.Fatal("aceptó un contenido modificado")
	}
}

// authenticated_preflight_makes_zero_zip_requests_and_no_staging_when_oversized,
// rejected_version_is_not_restaged_after_rollback y los casos de eligible/tag_matches
func TestPreflightPrecedesDownload(t *testing.T) {
	for _, tc := range []struct {
		name, current, rejected, tag         string
		compressed, expanded                 uint64
		draft, download, setup, readManifest bool
	}{
		{name: "válida", current: "0.0.989", download: true, readManifest: true},
		{name: "límites exactos", current: "0.0.989", compressed: zipLimit, expanded: expandedLimit, download: true, readManifest: true},
		{name: "ZIP de más", current: "0.0.989", compressed: zipLimit + 1, setup: true, readManifest: true},
		{name: "expandido de más", current: "0.0.989", expanded: expandedLimit + 1, setup: true, readManifest: true},
		{name: "instalada", current: "0.0.990"},
		{name: "más antigua", current: "0.0.991"},
		{name: "revertida", current: "0.0.989", rejected: "0.0.990"},
		{name: "borrador", current: "0.0.989", draft: true},
		{name: "etiqueta antigua", current: "0.0.989", tag: "native-beta-v0.0.990"},
		{name: "etiqueta ajena a la oferta", current: "0.0.989", tag: "hub-beta-v0.0.991", compressed: zipLimit + 1, readManifest: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			verify, key := authority(t)
			offer := hubOffer("0.0.990", []byte("zip"))
			if tc.compressed != 0 {
				offer.CompressedBytes = tc.compressed
			}
			if tc.expanded != 0 {
				offer.ExpandedBytes = tc.expanded
			}
			tag := tc.tag
			if tag == "" {
				tag = tagPrefix + "0.0.990"
			}
			manifests, downloads := 0, 0
			stop := errors.New("la prueba no descarga paquetes grandes")
			feed := Feed{verify: verify,
				query: func(_ context.Context, url string, _ int64) ([]byte, error) {
					if url == releasesURL {
						return fmt.Appendf(nil, `[{"draft":%t,"tag_name":%q,"otro":1}]`, tc.draft, tag), nil
					}
					manifests++
					return envelope(t, key, encode(t, offer)), nil
				},
				fetch: func(context.Context, Offer, string) error { downloads++; return stop },
			}
			staging := filepath.Join(t.TempDir(), "staging")
			found, err := feed.Check(context.Background(), tc.current, staging, tc.rejected)
			if found != nil || errors.Is(err, ErrSetupRequired) != tc.setup || errors.Is(err, stop) != tc.download || err != nil && !tc.setup && !tc.download {
				t.Fatalf("%v %v", found, err)
			}
			if (downloads == 1) != tc.download || (manifests == 1) != tc.readManifest {
				t.Fatalf("manifiestos=%d descargas=%d", manifests, downloads)
			}
			if tc.download {
				requireNoFiles(t, staging)
			} else {
				requireAbsent(t, staging)
			}
		})
	}
}

// oversized_offer_from_another_tag_does_not_block_the_next_valid_release
func TestMismatchedOversizedOfferDoesNotBlock(t *testing.T) {
	verify, key := authority(t)
	pkg := []byte("hello")
	unrelated := hubOffer("0.0.995", pkg)
	unrelated.CompressedBytes = zipLimit + 1
	s := newServer(t)
	s.publish(t, key, hubOffer("0.0.990", pkg), pkg, "0.0.990", "0.0.991")
	s.body(assetPath("0.0.991", manifestName), envelope(t, key, encode(t, unrelated)))
	found, err := s.feed(verify).Check(context.Background(), "0.0.989", t.TempDir(), "")
	if err != nil || found == nil || found.Offer.Version != "0.0.990" {
		t.Fatalf("%v %v", found, err)
	}
}

// qa_check_downloads_the_signed_package_from_loopback_only,
// qa_check_rejects_a_package_one_byte_off_and_leaves_no_download y
// package_rejects_wrong_sha_and_size_limit
func TestDownloadOverHTTPS(t *testing.T) {
	for _, tc := range []struct {
		served string
		good   bool
	}{{"hello", true}, {"hellp", false}, {"hello!", false}, {"hell", false}} {
		t.Run(tc.served, func(t *testing.T) {
			verify, key := authority(t)
			offer := hubOffer("0.0.990", []byte("hello"))
			s := newServer(t)
			s.publish(t, key, offer, []byte(tc.served), "0.0.990")
			staging := t.TempDir()
			found, err := s.feed(verify).Check(context.Background(), "0.0.989", staging, "")
			want := []string{listPath, assetPath("0.0.990", manifestName), assetPath("0.0.990", packageName)}
			if got := s.requests(); !slices.Equal(got, want) {
				t.Fatal(got)
			}
			if s.agents[0] != "Vantare-Hub-Beta" {
				t.Fatal(s.agents)
			}
			if !tc.good {
				if err == nil {
					t.Fatal("aceptó el paquete")
				}
				requireNoFiles(t, staging)
				return
			}
			if err != nil || found == nil || found.Offer.URL != offer.URL {
				t.Fatalf("%v %v", found, err)
			}
			if got, err := os.ReadFile(filepath.Join(staging, offer.SHA256+".zip")); err != nil || string(got) != "hello" {
				t.Fatalf("%q %v", got, err)
			}
		})
	}
}

// download_requires_exact_signed_length_and_hash
func TestSavedDownloadIsExact(t *testing.T) {
	for _, tc := range []struct {
		length    uint64
		wrongHash bool
	}{{4, false}, {5, false}, {6, false}, {5, true}} {
		offer := hubOffer("0.0.990", []byte("hello"))
		offer.CompressedBytes = tc.length
		if tc.wrongHash {
			offer.SHA256 = strings.Repeat("0", 64)
		}
		err := saveDownload(strings.NewReader("hello"), offer, filepath.Join(t.TempDir(), "package.download"))
		if (err == nil) != (tc.length == 5 && !tc.wrongHash) {
			t.Errorf("%+v: %v", tc, err)
		}
	}
}

// altered_cached_archive_is_removed_before_redownload y
// abandoned_partial_download_can_be_retried
func TestCacheAndPartialAreRepaired(t *testing.T) {
	offer := hubOffer("0.0.990", []byte("authentic"))
	for _, cached := range []string{"tampered!", "short", "authentic"} {
		staging := t.TempDir()
		target := filepath.Join(staging, offer.SHA256+".zip")
		partial := filepath.Join(staging, offer.SHA256+".download")
		for path, text := range map[string]string{target: cached, partial: "partial"} {
			if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		downloads := 0
		feed := Feed{fetch: func(_ context.Context, o Offer, path string) error {
			downloads++
			return saveDownload(strings.NewReader("authentic"), o, path)
		}}
		if err := feed.cache(context.Background(), staging, offer); err != nil {
			t.Fatal(err)
		}
		if got, err := os.ReadFile(target); err != nil || string(got) != "authentic" {
			t.Fatalf("%q %v", got, err)
		}
		if want := cached != "authentic"; (downloads == 1) != want {
			t.Fatalf("%q: %d descargas", cached, downloads)
		}
		if cached != "authentic" {
			requireAbsent(t, partial)
		}
	}
}

// Un corte o un cierre a mitad de descarga no deja paquete ni parcial.
func TestInterruptedDownloadLeavesNothing(t *testing.T) {
	for _, cancelled := range []bool{false, true} {
		verify, key := authority(t)
		offer := hubOffer("0.0.990", []byte("hello"))
		s := newServer(t)
		s.publish(t, key, offer, nil, "0.0.990")
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		s.mu.Lock()
		s.routes[assetPath("0.0.990", packageName)] = func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Length", "5")
			io.WriteString(w, "he")
			w.(http.Flusher).Flush()
			if cancelled {
				cancel()
				<-r.Context().Done()
			}
		}
		s.mu.Unlock()
		staging := t.TempDir()
		found, err := s.feed(verify).Check(ctx, "0.0.989", staging, "")
		if err == nil || found != nil {
			t.Fatalf("cancelada=%t: %v %v", cancelled, found, err)
		}
		requireNoFiles(t, staging)
	}
}

func TestCancelledCheckAsksNothing(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s := newServer(t)
	found, err := s.feed(nil).Check(ctx, "0.0.989", t.TempDir(), "")
	if found != nil || err != nil || len(s.requests()) != 0 {
		t.Fatalf("%v %v", found, err)
	}
}

// Los límites de la lista y del manifiesto, y una respuesta que no es 200.
func TestResponsesAreBounded(t *testing.T) {
	verify, _ := authority(t)
	for name, list := range map[string][]byte{
		"demasiado grande": append([]byte("[]"), bytes.Repeat([]byte(" "), 512*1024)...),
		"null":             []byte("null"),
		"sin draft":        []byte(`[{"tag_name":"hub-beta-v0.0.990"}]`),
		"elemento null":    []byte(`[null]`),
		"ausente":          nil,
	} {
		s := newServer(t)
		if list != nil {
			s.body(listPath, list)
		}
		if _, err := s.feed(verify).Check(context.Background(), "0.0.989", t.TempDir(), ""); err == nil {
			t.Errorf("aceptó lista %s", name)
		}
	}
	s := newServer(t)
	s.body(listPath, []byte(`[{"draft":false,"tag_name":"hub-beta-v0.0.990"}]`))
	s.body(assetPath("0.0.990", manifestName), bytes.Repeat([]byte(" "), documentLimit+1))
	staging := filepath.Join(t.TempDir(), "staging")
	found, err := s.feed(func([]byte) ([]byte, error) { t.Error("verificó un manifiesto enorme"); return nil, io.EOF }).
		Check(context.Background(), "0.0.989", staging, "")
	if found != nil || err != nil {
		t.Fatalf("%v %v", found, err)
	}
	requireAbsent(t, staging)
}

// production_transport_rejects_cleartext_without_a_connection y
// qa_check_never_follows_a_redirect (distribución sí sigue hasta tres, en HTTPS).
func TestTransportIsHTTPSOnly(t *testing.T) {
	called := make(chan struct{}, 1)
	clear := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called <- struct{}{} }))
	defer clear.Close()
	verify, _ := authority(t)
	if _, err := NewFeed().query(context.Background(), clear.URL, 10); err == nil {
		t.Fatal("aceptó HTTP")
	}
	s := newServer(t)
	s.mu.Lock()
	s.routes[listPath] = func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, clear.URL, http.StatusFound) }
	for i, hops := range []string{"/1", "/2", "/3", "/4"} {
		next := fmt.Sprintf("/%d", i+2)
		s.routes[hops] = func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, next, http.StatusFound) }
	}
	s.routes["/5"] = func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "[]") }
	s.mu.Unlock()
	feed := s.feed(verify)
	if _, err := feed.query(context.Background(), releasesURL, 10); err == nil {
		t.Fatal("siguió una redirección a HTTP")
	}
	select {
	case <-called:
		t.Fatal("conectó en claro")
	default:
	}
	if _, err := feed.query(context.Background(), s.URL+"/2", 10); err != nil {
		t.Fatalf("tres redirecciones: %v", err)
	}
	if _, err := feed.query(context.Background(), s.URL+"/1", 10); err == nil {
		t.Fatal("siguió cuatro redirecciones")
	}
}

// package_budget_allows_256_mib_at_64_kib_per_second y
// package_download_has_a_separate_longer_deadline
func TestDeadlines(t *testing.T) {
	if packageTimeout < time.Duration(zipLimit/(64*1024))*time.Second || queryTimeout > 30*time.Second || packageTimeout <= queryTimeout {
		t.Fatal("plazos")
	}
}

// extracted_total_and_compressed_length_must_match_the_signed_sizes
func TestSignedSizes(t *testing.T) {
	root := t.TempDir()
	archive := filepath.Join(root, "archive.zip")
	for path, text := range map[string]string{filepath.Join(root, "manifest.json"): "{}", archive: "small"} {
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		length, expanded      uint64
		files                 []uint64
		archiveOK, expandedOK bool
	}{
		{5, 7, []uint64{5}, true, true},
		{6, 8, []uint64{5}, false, false},
		{4, 6, []uint64{5}, false, false},
		{5, 1, []uint64{^uint64(0)}, true, false},
	} {
		offer := Offer{CompressedBytes: tc.length, ExpandedBytes: tc.expanded}
		if err := offer.verifyArchiveLength(archive); (err == nil) != tc.archiveOK {
			t.Errorf("ZIP %+v: %v", tc, err)
		}
		if err := offer.verifyExpanded(root, tc.files); (err == nil) != tc.expandedOK {
			t.Errorf("expandido %+v: %v", tc, err)
		}
	}
}
