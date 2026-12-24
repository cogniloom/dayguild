package httpapi

import (
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"github.com/cogniloom/dayguild/internal/core"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

func TestAssetEncodingAndValidators(t *testing.T) {
	s, err := New(nil, Config{PublicURL: "https://strata.test", Assets: fstest.MapFS{"index.html": &fstest.MapFile{Data: []byte("<h1>Strata</h1>")}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		header string
		gzip   bool
	}{
		{"", false}, {"gzip", true}, {"gzip;q=0", false}, {"xgzip", false}, {"*", true}, {"*;q=1,gzip;q=0", false}, {"gzip;q=0.5", true}, {"GZIP", true}, {"gzip;q=NaN", false}, {"gzip;q=2", false}, {"identity", false},
	} {
		t.Run(tc.header, func(t *testing.T) {
			w := request(s, "GET", "/", nil, map[string]string{"Accept-Encoding": tc.header})
			encoded := w.Header().Get("Content-Encoding") == "gzip"
			if encoded != tc.gzip {
				t.Fatalf("gzip = %v, want %v", encoded, tc.gzip)
			}
			raw := w.Body.Bytes()
			if encoded {
				z, e := gzip.NewReader(bytes.NewReader(raw))
				if e != nil {
					t.Fatal(e)
				}
				raw, e = io.ReadAll(z)
				z.Close()
				if e != nil {
					t.Fatal(e)
				}
			}
			if string(raw) != "<h1>Strata</h1>" {
				t.Fatal(string(raw))
			}
			tag := w.Header().Get("ETag")
			for _, match := range []string{tag, strings.TrimPrefix(tag, "W/"), `"other", ` + tag, "*"} {
				got := request(s, "GET", "/", nil, map[string]string{"If-None-Match": match})
				if got.Code != 304 || got.Body.Len() != 0 {
					t.Fatal(got.Code, got.Body.String())
				}
			}
		})
	}
	head := request(s, "HEAD", "/", nil, nil)
	if head.Body.Len() != 0 || head.Code != 200 {
		t.Fatal(head.Code, head.Body)
	}
}

func TestLoginLimiterBoundAndNormalizedIdentity(t *testing.T) {
	s, err := New(nil, Config{PublicURL: "https://strata.test"})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < maxLoginLimiters; i++ {
		s.limits[fmt.Sprint(i)] = limiter{Count: 1, Reset: time.Now().Add(time.Hour)}
	}
	for i := 0; i < 25; i++ {
		w := request(s, "POST", "/api/auth/login", map[string]string{"email": fmt.Sprintf("new-%d@example.test", i), "password": "wrong"}, nil)
		if w.Code != 429 {
			t.Fatal(w.Code)
		}
	}
	if len(s.limits) != maxLoginLimiters {
		t.Fatal("unbounded limiter map", len(s.limits))
	}
	s.limits = map[string]limiter{"192.0.2.1/admin@example.test": {Count: 8, Reset: time.Now().Add(time.Hour)}}
	w := request(s, "POST", "/api/auth/login", map[string]string{"email": "  AdMiN@example.test  ", "password": "wrong"}, nil)
	if w.Code != 429 || len(s.limits) != 1 {
		t.Fatal("identity normalization bypass", w.Code, len(s.limits))
	}
}

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, errors.New("interrupted upload") }
func TestRequestBodyDistinguishesInterruptedAndOversized(t *testing.T) {
	for _, tc := range []struct {
		name   string
		reader io.Reader
		status int
	}{
		{"interrupted", failingReader{}, 400}, {"oversized", strings.NewReader(strings.Repeat(" ", 2<<20+1)), 413}, {"invalid", strings.NewReader("not-json"), 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest("POST", "/", tc.reader)
			r.Header.Set("Content-Type", "application/json")
			_, err := body(httptest.NewRecorder(), r)
			if core.StatusOf(err) != tc.status {
				t.Fatal(err)
			}
		})
	}
}
func TestPublicURLMustBeBareOrigin(t *testing.T) {
	for _, u := range []string{"https://user:pass@strata.test", "https://strata.test?query=yes", "https://strata.test?", "https://strata.test#fragment", "https://strata.test/path"} {
		if _, err := New(nil, Config{PublicURL: u}); err == nil {
			t.Errorf("accepted %s", u)
		}
	}
	for _, u := range []string{"https://strata.test", "http://localhost:7080/", "http://[::1]:7080"} {
		if _, err := New(nil, Config{PublicURL: u}); err != nil {
			t.Errorf("rejected %s: %v", u, err)
		}
	}
}
