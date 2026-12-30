package server

import (
	"compress/gzip"
	"io"
	"net/http"
	"strings"
	"sync"
)

const jsonCompressionThreshold = 1024

var gzipWriters = sync.Pool{New: func() any {
	w, _ := gzip.NewWriterLevel(io.Discard, gzip.BestSpeed)
	return w
}}

// compressJSON gzips larger JSON API responses. Inventories repeat their keys
// and shrink about tenfold, which matters on a slow or distant connection.
// Session responses carry the CSRF token and stay uncompressed, so their length
// says nothing about it. Event streams, downloads and assets are left alone.
func compressJSON(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || !strings.HasPrefix(r.URL.Path, "/api/v1/") || strings.HasPrefix(r.URL.Path, "/api/v1/auth/") || r.URL.Path == "/api/v1/events" || !acceptsGzip(r) {
			next.ServeHTTP(w, r)
			return
		}
		cw := &jsonCompressor{ResponseWriter: w}
		next.ServeHTTP(cw, r)
		cw.finish()
	})
}

func acceptsGzip(r *http.Request) bool {
	for _, field := range r.Header.Values("Accept-Encoding") {
		for _, token := range strings.Split(field, ",") {
			// Browsers send plain names; any weight means "send it as it is".
			if strings.EqualFold(strings.TrimSpace(token), "gzip") {
				return true
			}
		}
	}
	return false
}

// jsonCompressor holds the status of a JSON response until the first write
// shows whether the body is worth compressing.
type jsonCompressor struct {
	http.ResponseWriter
	held int
	sent bool
	gzip *gzip.Writer
}

func (w *jsonCompressor) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *jsonCompressor) WriteHeader(status int) {
	if w.sent || w.held != 0 {
		return
	}
	h := w.Header()
	if status >= 200 && status != http.StatusNoContent && status != http.StatusNotModified && strings.HasPrefix(h.Get("Content-Type"), "application/json") && h.Get("Content-Encoding") == "" && h.Get("Content-Length") == "" {
		w.held = status
		return
	}
	w.sent = status >= 200
	w.ResponseWriter.WriteHeader(status)
}

func (w *jsonCompressor) Write(b []byte) (int, error) {
	if !w.sent {
		if w.held == 0 {
			w.WriteHeader(http.StatusOK)
		}
		if w.held != 0 {
			w.Header().Add("Vary", "Accept-Encoding")
			if len(b) >= jsonCompressionThreshold {
				w.Header().Set("Content-Encoding", "gzip")
				w.gzip = gzipWriters.Get().(*gzip.Writer)
				w.gzip.Reset(w.ResponseWriter)
			}
			w.send()
		}
	}
	if w.gzip != nil {
		return w.gzip.Write(b)
	}
	return w.ResponseWriter.Write(b)
}

func (w *jsonCompressor) send() {
	w.sent = true
	w.ResponseWriter.WriteHeader(w.held)
}

// finish is skipped when the handler panics: the truncated stream then fails to
// decode instead of passing for a complete response.
func (w *jsonCompressor) finish() {
	if !w.sent && w.held != 0 {
		w.send()
	}
	if w.gzip != nil {
		w.gzip.Close()
		w.gzip.Reset(io.Discard)
		gzipWriters.Put(w.gzip)
	}
}
