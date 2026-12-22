package supervisor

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
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"vantare/core/internal/jsonx"
)

func testOffer(kind FeedKind, payload []byte) Offer {
	schema, product, _, _, _ := kind.metadata()
	h := sha256.Sum256(payload)
	o := Offer{Schema: schema, Product: product, Channel: "beta", Version: "0.0.990", SHA256: hex.EncodeToString(h[:]), Notes: "Seguridad"}
	o.URL = releaseBase + kind.tagPrefix() + o.Version + "/" + packageName
	if kind == HubFeed {
		o.CompressedBytes = uint64(len(payload))
		o.ExpandedBytes = expandedLimit
	}
	return o
}

func signFixture(t *testing.T, private ed25519.PrivateKey, payload []byte) []byte {
	t.Helper()
	raw, err := jsonx.Marshal(struct {
		Payload   string `json:"payload"`
		Signature string `json:"signature"`
	}{
		base64.StdEncoding.EncodeToString(payload), base64.StdEncoding.EncodeToString(ed25519.Sign(private, payload)),
	})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func fixtureAuthority(t *testing.T) (func([]byte) ([]byte, error), ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return SignedVerifier(pub), priv
}

func offerJSON(t *testing.T, offer Offer) []byte {
	t.Helper()
	raw, err := jsonx.Marshal(offer)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestSignedOfferRejectsChangedEnvelopeAndAuthority(t *testing.T) {
	verify, key := fixtureAuthority(t)
	other, _ := fixtureAuthority(t)
	payload := offerJSON(t, testOffer(HubFeed, []byte("zip")))
	signed := signFixture(t, key, payload)
	feed := NewFeed(HubFeed, verify)
	if _, err := feed.Verify(signed); err != nil {
		t.Fatal(err)
	}
	if _, err := NewFeed(HubFeed, other).Verify(signed); err == nil {
		t.Fatal("aceptó otra autoridad")
	}
	var envelope map[string]string
	if err := json.Unmarshal(signed, &envelope); err != nil {
		t.Fatal(err)
	}
	envelope["payload"] = base64.StdEncoding.EncodeToString(append(payload, ' '))
	modified, err := jsonx.Marshal(envelope)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][]byte{
		modified, []byte(`{"payload":"","signature":"","surprise":1}`),
		[]byte(`{"payload":"","payload":"","signature":""}`), []byte(`{"payload":null,"signature":""}`),
		[]byte(`{"payload":"!!!!","signature":""}`), []byte(`{"payload":"","signature":"AA=="}`),
		bytes.Repeat([]byte(" "), manifestLimit+1),
	} {
		if _, err := feed.Verify(bad); err == nil {
			t.Fatal("aceptó firma inválida")
		}
	}
}

func TestOfferRejectsInvalidContract(t *testing.T) {
	for _, kind := range []FeedKind{LegacyFeed, HubFeed} {
		offer := testOffer(kind, []byte("zip"))
		if kind == HubFeed {
			offer.CompressedBytes = zipLimit
		}
		if err := offer.validate(kind); err != nil {
			t.Fatal(err)
		}
		for _, tc := range []struct {
			name   string
			change func(*Offer)
		}{
			{"schema", func(o *Offer) { o.Schema = 3 }},
			{"product", func(o *Offer) { o.Product = "wrong" }},
			{"channel", func(o *Offer) { o.Channel = "nightly" }},
			{"origin", func(o *Offer) { o.URL = "https://example.invalid/x.zip" }},
			{"namespace", func(o *Offer) { o.URL = strings.Replace(o.URL, kind.tagPrefix(), "other-beta-v", 1) }},
			{"version", func(o *Offer) { o.Version = "01.0.990"; o.URL = strings.Replace(o.URL, "0.0.990", "01.0.990", 1) }},
			{"sha upper", func(o *Offer) { o.SHA256 = strings.ToUpper(o.SHA256) }},
			{"sha short", func(o *Offer) { o.SHA256 = "f" }},
			{"notes", func(o *Offer) { o.Notes = strings.Repeat("x", 8193) }},
		} {
			t.Run(fmt.Sprintf("%d/%s", kind, tc.name), func(t *testing.T) {
				bad := offer
				tc.change(&bad)
				if err := bad.validate(kind); err == nil {
					t.Fatal("aceptó oferta inválida")
				}
			})
		}
		var fields map[string]any
		if err := json.Unmarshal(offerJSON(t, offer), &fields); err != nil {
			t.Fatal(err)
		}
		for _, tc := range []struct {
			field string
			bad   any
		}{
			{"surprise", true}, {"notes", nil}, {"schema", 1.5}, {"compressed_bytes", -1}, {"expanded_bytes", 1.5},
		} {
			copy := make(map[string]any)
			for k, v := range fields {
				copy[k] = v
			}
			copy[tc.field] = tc.bad
			raw, err := jsonx.Marshal(copy)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := decodeOffer(raw, kind); err == nil {
				t.Errorf("aceptó %s=%v", tc.field, tc.bad)
			}
		}
	}
	for _, size := range [][2]uint64{{zipLimit + 1, expandedLimit}, {zipLimit, expandedLimit + 1}, {0, 1}, {1, 0}} {
		offer := testOffer(HubFeed, []byte("zip"))
		offer.CompressedBytes, offer.ExpandedBytes = size[0], size[1]
		err := offer.validate(HubFeed)
		if err == nil || (size[0] > zipLimit || size[1] > expandedLimit) && !errors.Is(err, ErrSetupRequired) {
			t.Fatalf("%v: %v", size, err)
		}
	}
	for _, invalid := range []string{"1", "1.2", "1.2.3.4", "01.0.0", "1.+2.3", "1.2.65536", "1.2.3-beta", "1.2. 3"} {
		if _, err := ParseVersion(invalid); err == nil {
			t.Errorf("aceptó versión %q", invalid)
		}
	}
}

func TestFeedPreflightPrecedesDownloads(t *testing.T) {
	for _, tc := range []struct {
		name, current, rejected                                  string
		wrongTag, wrongAuthority, oversized, draft, fetch, setup bool
	}{
		{name: "válida", current: "0.0.989", fetch: true},
		{name: "instalada", current: "0.0.990"},
		{name: "anterior", current: "0.0.991"},
		{name: "revertida", current: "0.0.989", rejected: "0.0.990"},
		{name: "borrador", current: "0.0.989", draft: true},
		{name: "otra autoridad", current: "0.0.989", wrongAuthority: true},
		{name: "firmada excede límite", current: "0.0.989", oversized: true, setup: true},
		{name: "excede límite pero etiqueta ajena", current: "0.0.989", wrongTag: true, oversized: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			directory := filepath.Join(t.TempDir(), "staging")
			verify, key := fixtureAuthority(t)
			if tc.wrongAuthority {
				_, key = fixtureAuthority(t)
			}
			pkg := []byte("zip")
			offer := testOffer(HubFeed, pkg)
			if tc.oversized {
				offer.CompressedBytes = zipLimit + 1
			}
			tag := "hub-beta-v0.0.990"
			if tc.wrongTag {
				tag = "hub-beta-v0.0.991"
			}
			calls := 0
			feed := Feed{
				kind: HubFeed, verify: verify,
				query: func(_ context.Context, url string, _ int64) ([]byte, error) {
					if url == releasesURL {
						return fmt.Appendf(nil, `[{"draft":%t,"tag_name":%q}]`, tc.draft, tag), nil
					}
					return signFixture(t, key, offerJSON(t, offer)), nil
				},
				fetch: func(ctx context.Context, o Offer, path string) error {
					calls++
					return saveDownload(ctx, bytes.NewReader(pkg), o, path, HubFeed)
				},
			}
			download, err := feed.Check(context.Background(), tc.current, directory, tc.rejected)
			if tc.setup != errors.Is(err, ErrSetupRequired) || err != nil && !tc.setup {
				t.Fatalf("err=%v", err)
			}
			if (download != nil) != tc.fetch || (calls != 0) != tc.fetch {
				t.Fatalf("resultado=%v descargas=%d", download != nil, calls)
			}
			if !tc.fetch {
				if _, err := os.Stat(directory); !os.IsNotExist(err) {
					t.Fatalf("staging existe: %v", err)
				}
			}
		})
	}
}

func TestWrongTagDoesNotBlockNextValidRelease(t *testing.T) {
	verify, key := fixtureAuthority(t)
	pkg := []byte("zip")
	valid := testOffer(HubFeed, pkg)
	wrong := valid
	wrong.CompressedBytes = zipLimit + 1
	feed := Feed{kind: HubFeed, verify: verify}
	feed.query = func(_ context.Context, url string, _ int64) ([]byte, error) {
		switch {
		case url == releasesURL:
			return []byte(`[{"draft":false,"tag_name":"hub-beta-v0.0.990"},{"draft":false,"tag_name":"hub-beta-v0.0.991"}]`), nil
		case strings.Contains(url, "0.0.991"):
			return signFixture(t, key, offerJSON(t, wrong)), nil
		default:
			return signFixture(t, key, offerJSON(t, valid)), nil
		}
	}
	feed.fetch = func(ctx context.Context, o Offer, path string) error {
		return saveDownload(ctx, bytes.NewReader(pkg), o, path, HubFeed)
	}
	got, err := feed.Check(context.Background(), "0.0.989", t.TempDir(), "")
	if err != nil || got == nil || got.Offer != valid {
		t.Fatalf("got=%v err=%v", got, err)
	}
}

func TestDownloadRejectsLengthHashAndRepairsCache(t *testing.T) {
	for _, kind := range []FeedKind{LegacyFeed, HubFeed} {
		pkg := []byte("zip")
		offer := testOffer(kind, pkg)
		for _, tc := range []struct {
			name, output string
			good         bool
		}{
			{"igual", "zip", true}, {"huella", "zop", false}, {"corto", "zi", false}, {"largo", "zip!", false},
		} {
			t.Run(fmt.Sprintf("%d/%s", kind, tc.name), func(t *testing.T) {
				staging := t.TempDir()
				target := filepath.Join(staging, offer.SHA256+".zip")
				partial := filepath.Join(staging, offer.SHA256+".download")
				for _, path := range []string{target, partial} {
					if err := os.WriteFile(path, []byte("old"), 0600); err != nil {
						t.Fatal(err)
					}
				}
				f := Feed{kind: kind, fetch: func(ctx context.Context, o Offer, path string) error {
					return saveDownload(ctx, strings.NewReader(tc.output), o, path, kind)
				}}
				err := f.cache(context.Background(), staging, offer)
				if tc.good != (err == nil) {
					t.Fatalf("err=%v", err)
				}
				if got, err := os.ReadFile(target); tc.good && (err != nil || !bytes.Equal(got, pkg)) || !tc.good && !os.IsNotExist(err) {
					t.Fatalf("target=%q err=%v", got, err)
				}
				if _, err := os.Stat(partial); !os.IsNotExist(err) {
					t.Fatalf("quedó parcial: %v", err)
				}
			})
		}
	}
}

func TestSignedExpansionAndArchiveSizes(t *testing.T) {
	path := t.TempDir()
	if err := os.WriteFile(filepath.Join(path, "manifest.json"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(path, "x.zip")
	if err := os.WriteFile(archive, []byte("zip"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		length, expanded      uint64
		files                 []uint64
		archiveOK, expandedOK bool
	}{
		{3, 5, []uint64{1, 2}, true, true},
		{2, 4, []uint64{1, 2}, false, false},
		{4, 6, []uint64{1, 2}, false, false},
		{3, 0, []uint64{^uint64(0)}, true, false},
	} {
		o := Offer{CompressedBytes: tc.length, ExpandedBytes: tc.expanded}
		if err := o.VerifyArchiveLength(archive); (err == nil) != tc.archiveOK {
			t.Fatalf("ZIP: %v", err)
		}
		if err := o.VerifyExpanded(path, tc.files); (err == nil) != tc.expandedOK {
			t.Fatalf("expandido: %v", err)
		}
	}
}

func TestHTTPFeedRejectsCleartextAndChecksLimit(t *testing.T) {
	called := make(chan struct{}, 1)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		select {
		case called <- struct{}{}:
		default:
		}
		io.WriteString(w, "abcd")
	}))
	defer s.Close()
	ctx := context.Background()
	if r, err := httpBody(ctx, httpClient(time.Second, true), s.URL, "test", true); err == nil {
		r.Close()
		t.Fatal("aceptó HTTP")
	}
	select {
	case <-called:
		t.Fatal("conectó antes del rechazo")
	default:
	}
	r, err := httpBody(ctx, httpClient(time.Second, false), s.URL, "test", false)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if _, err := readLimit(r, 3); err == nil {
		t.Fatal("aceptó una respuesta demasiado grande")
	}
	if hubTimeout < time.Duration(zipLimit/(64*1024))*time.Second || legacyTimeout <= queryTimeout {
		t.Fatal("plazo de descarga insuficiente")
	}
}
