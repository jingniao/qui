package server

import (
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestStaticAssetCompression(t *testing.T) {
	files := fstest.MapFS{"assets/a.js": {Data: []byte("source")}, "assets/a.js.br": {Data: []byte("brotli")}, "assets/a.js.gz": {Data: []byte("gzip")}, "assets/b.js": {Data: []byte("plain")}}
	h := staticHandler(files, nil)
	for _, c := range []struct {
		path, method, encoding, span, expected, body string
		code                                         int
	}{
		{"a", "GET", "gzip, br", "", "br", "brotli", 200},
		{"a", "GET", "gzip;q=1,br;q=0.5", "", "gzip", "gzip", 200},
		{"a", "GET", "*;q=1,br;q=0", "", "gzip", "gzip", 200},
		{"a", "GET", "gzip;q=0,br;q=0", "", "", "source", 200},
		{"a", "GET", "identity;q=1,gzip;q=0.1", "", "", "source", 200},
		{"a", "GET", "br", "bytes=0-2", "", "sou", 206},
		{"a", "HEAD", "gzip", "", "gzip", "", 200},
		{"b", "GET", "br", "", "", "plain", 200},
	} {
		req := httptest.NewRequest(c.method, "/assets/"+c.path+".js", nil)
		req.Header.Set("Accept-Encoding", c.encoding)
		if c.span != "" {
			req.Header.Set("Range", c.span)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != c.code || w.Header().Get("Content-Encoding") != c.expected || w.Body.String() != c.body || w.Header().Get("Vary") != "Accept-Encoding" || !strings.Contains(w.Header().Get("Content-Type"), "javascript") || !strings.Contains(w.Header().Get("Cache-Control"), "immutable") {
			t.Errorf("%+v: %d %v %q", c, w.Code, w.Header(), w.Body.String())
		}
	}
}
