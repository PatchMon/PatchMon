package server

import (
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestSPAHandlerCachingAndCompression(t *testing.T) {
	body := &fstest.MapFile{Data: []byte(strings.Repeat("patchmon ", 500))}
	h := SPAHandler(fstest.MapFS{
		"index.html":                {Data: []byte("<!doctype html><title>PatchMon</title>")},
		"assets/index-Ab12Cd34.js":  body,
		"assets/index-Ab12Cd34.css": body,
		"assets/logo_dark.png":      body,
	})

	const noCache = "no-cache, no-store, must-revalidate"
	const immutable = "public, max-age=31536000, immutable"
	tests := []struct {
		path, wantCache, wantEncoding string
	}{
		{"/", noCache, "gzip"},
		{"/hosts", noCache, "gzip"},
		{"/assets/index-Ab12Cd34.js", immutable, "gzip"},
		{"/assets/index-Ab12Cd34.css", immutable, "gzip"},
		{"/assets/logo_dark.png", "", ""},
		// Removed by an upgrade: the index.html fallback must not be cached as the script.
		{"/assets/index-0ld0ld00.js", noCache, "gzip"},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tt.path, nil)
			req.Header.Set("Accept-Encoding", "gzip")
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d", rec.Code)
			}
			if got := rec.Header().Get("Cache-Control"); got != tt.wantCache {
				t.Errorf("Cache-Control = %q, want %q", got, tt.wantCache)
			}
			if got := rec.Header().Get("Content-Encoding"); got != tt.wantEncoding {
				t.Errorf("Content-Encoding = %q, want %q", got, tt.wantEncoding)
			}
		})
	}
}

func TestSPAHandlerIgnoresRange(t *testing.T) {
	js := strings.Repeat("patchmon ", 500)
	h := SPAHandler(fstest.MapFS{"assets/index-Ab12Cd34.js": {Data: []byte(js)}})

	req := httptest.NewRequest(http.MethodGet, "/assets/index-Ab12Cd34.js", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	req.Header.Set("Range", "bytes=0-99")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK || rec.Header().Get("Content-Range") != "" {
		t.Fatalf("status = %d, Content-Range = %q, want a full 200", rec.Code, rec.Header().Get("Content-Range"))
	}
	zr, err := gzip.NewReader(rec.Body)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := io.ReadAll(zr); err != nil || string(got) != js {
		t.Fatalf("decompressed %d bytes (err %v), want %d", len(got), err, len(js))
	}
}
