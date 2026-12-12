package server

import (
	"io/fs"
	"net/http"
	"path"
	"strconv"
	"strings"
)

// Only immutable public build assets have compressed variants. Keep the
// original URL and media type, and let FileServer handle GET, HEAD and 304.
func serveCompressedAsset(files fs.FS, server http.Handler, w http.ResponseWriter, r *http.Request, name string) bool {
	var media string
	switch path.Ext(name) {
	case ".js":
		media = "text/javascript; charset=utf-8"
	case ".css":
		media = "text/css; charset=utf-8"
	case ".svg":
		media = "image/svg+xml"
	default:
		return false
	}
	w.Header().Add("Vary", "Accept-Encoding")
	if r.Header.Get("Range") != "" {
		return false
	}
	quality := map[string]float64{}
	for _, field := range r.Header.Values("Accept-Encoding") {
		for _, token := range strings.Split(field, ",") {
			encoding, param, hasParam := strings.Cut(strings.ToLower(token), ";")
			q := 1.0
			if hasParam {
				key, value, _ := strings.Cut(param, "=")
				parsed, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
				if strings.TrimSpace(key) != "q" || err != nil || !(parsed >= 0 && parsed <= 1) {
					parsed = 0
				}
				q = parsed
			}
			quality[strings.TrimSpace(encoding)] = q
		}
	}
	choice, suffix := "", ""
	best := quality["identity"]
	for _, variant := range []struct{ coding, suffix string }{{"br", ".br"}, {"gzip", ".gz"}} {
		q, ok := quality[variant.coding]
		if !ok {
			q = quality["*"]
		}
		if q <= 0 || q < best || (q == best && choice != "") {
			continue
		}
		if info, err := fs.Stat(files, name+variant.suffix); err != nil || info.IsDir() {
			continue
		}
		choice, suffix, best = variant.coding, variant.suffix, q
	}
	if choice == "" {
		return false
	}
	req := r.Clone(r.Context())
	req.URL.Path = "/" + name + suffix
	w.Header().Set("Content-Type", media)
	w.Header().Set("Content-Encoding", choice)
	server.ServeHTTP(w, req)
	return true
}
