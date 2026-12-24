package httpapi

import (
	"net/http"
	"strings"
	"testing"
	"testing/fstest"
)

func TestPublicSiteRoutesAndAssetTypes(t *testing.T) {
	base, _ := fixture(t)
	s, err := New(base.Service, Config{PublicURL: "https://strata.example.test", Assets: fstest.MapFS{
		"index.html":   &fstest.MapFile{Data: []byte("workspace")},
		"site.html":    &fstest.MapFile{Data: []byte("public site")},
		"preview.webp": &fstest.MapFile{Data: []byte("image")},
		"font.woff2":   &fstest.MapFile{Data: []byte("font")},
		"mark.svg":     &fstest.MapFile{Data: []byte("<svg/>")},
	}})
	if err != nil {
		t.Fatal(err)
	}
	for _, route := range []string{"/site", "/site/", "/site.html"} {
		t.Run(route, func(t *testing.T) {
			w := request(s, http.MethodGet, route, nil, nil)
			if w.Code != 200 || w.Body.String() != "public site" || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") {
				t.Fatalf("GET: %d %s %s", w.Code, w.Header(), w.Body)
			}
			if w.Header().Get("Cache-Control") != "no-cache" || w.Header().Get("ETag") == "" {
				t.Fatal(w.Header())
			}
			head := request(s, http.MethodHead, route, nil, nil)
			if head.Code != 200 || head.Body.Len() != 0 || head.Header().Get("ETag") != w.Header().Get("ETag") {
				t.Fatalf("HEAD: %d %s", head.Code, head.Header())
			}
			if cached := request(s, http.MethodGet, route, nil, map[string]string{"If-None-Match": w.Header().Get("ETag")}); cached.Code != 304 || cached.Body.Len() != 0 {
				t.Fatalf("cache: %d", cached.Code)
			}
			if gz := request(s, http.MethodGet, route, nil, map[string]string{"Accept-Encoding": "gzip"}); gz.Code != 200 || gz.Header().Get("Content-Encoding") != "gzip" {
				t.Fatalf("gzip: %d %s", gz.Code, gz.Header())
			}
		})
	}
	for route, want := range map[string]string{"/preview.webp": "image/webp", "/font.woff2": "font/woff2", "/mark.svg": "image/svg+xml"} {
		w := request(s, http.MethodGet, route, nil, nil)
		if w.Code != 200 || w.Header().Get("Content-Type") != want {
			t.Fatalf("%s: %d %s", route, w.Code, w.Header())
		}
	}
	if w := request(s, http.MethodGet, "/", nil, nil); w.Code != 200 || w.Body.String() != "workspace" {
		t.Fatalf("root changed: %d %s", w.Code, w.Body)
	}
	if w := request(s, http.MethodGet, "/missing", nil, nil); w.Code != 404 {
		t.Fatalf("unknown: %d", w.Code)
	}
	if w := request(s, http.MethodPost, "/site", nil, nil); w.Code != 405 {
		t.Fatalf("POST: %d", w.Code)
	}
	if w := request(s, http.MethodGet, "/api/v1/bootstrap", nil, nil); w.Code != 401 {
		t.Fatalf("API auth: %d", w.Code)
	}
}
