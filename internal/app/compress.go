package app

import (
	"compress/gzip"
	"net/http"
	"strings"
	"sync"
)

var gzips = sync.Pool{New: func() any { return gzip.NewWriter(nil) }}

// compress sends styles, scripts and pages gzipped to browsers that take it: a quarter of the bytes. Pictures and
// ZIPs are small already and pass through. The pages of an account are left alone: they hold private things next to
// text from the address, and the size of a compressed answer can give such things away (BREACH).
func compress(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			next.ServeHTTP(w, r)
			return
		}
		_, err := r.Cookie(sessionCookie)
		z := &gzipWriter{ResponseWriter: w, pages: err != nil, takes: r.Header.Get("Range") == "" && takesGzip(r.Header.Get("Accept-Encoding"))}
		next.ServeHTTP(z, r)
		z.close()
	})
}

func takesGzip(accept string) bool {
	for _, e := range strings.Split(accept, ",") {
		if name, q, _ := strings.Cut(strings.TrimSpace(e), ";"); strings.TrimSpace(name) == "gzip" {
			return strings.Trim(strings.TrimPrefix(strings.ReplaceAll(q, " ", ""), "q="), "0.") != "" || q == ""
		}
	}
	return false
}

// gzipWriter decides with the headers of the answer whether the body is compressed.
type gzipWriter struct {
	http.ResponseWriter
	pages   bool // HTML too
	takes   bool // the browser takes gzip
	decided bool
	gz      *gzip.Writer
}

func (z *gzipWriter) WriteHeader(code int) {
	if code >= 200 && !z.decided {
		z.decided = true
		h := z.Header()
		if z.wants(h.Get("Content-Type")) {
			h.Add("Vary", "Accept-Encoding")
			if z.takes && code == http.StatusOK && h.Get("Content-Encoding") == "" && h.Get("ETag") == "" {
				h.Set("Content-Encoding", "gzip")
				h.Del("Content-Length")
				h.Del("Accept-Ranges")
				z.gz = gzips.Get().(*gzip.Writer)
				z.gz.Reset(z.ResponseWriter)
			}
		}
	}
	z.ResponseWriter.WriteHeader(code)
}

func (z *gzipWriter) wants(typ string) bool {
	typ, _, _ = strings.Cut(typ, ";")
	switch typ {
	case "text/css", "text/javascript", "application/javascript", "image/svg+xml", "application/manifest+json":
		return true
	}
	return typ == "text/html" && z.pages
}

func (z *gzipWriter) Write(b []byte) (int, error) {
	if !z.decided {
		if z.Header().Get("Content-Type") == "" {
			z.Header().Set("Content-Type", http.DetectContentType(b))
		}
		z.WriteHeader(http.StatusOK)
	}
	if z.gz != nil {
		return z.gz.Write(b)
	}
	return z.ResponseWriter.Write(b)
}

func (z *gzipWriter) FlushError() error {
	if z.gz != nil {
		z.gz.Flush()
	}
	return http.NewResponseController(z.ResponseWriter).Flush()
}

func (z *gzipWriter) Unwrap() http.ResponseWriter { return z.ResponseWriter }

func (z *gzipWriter) close() {
	if z.gz != nil {
		z.gz.Close()
		gzips.Put(z.gz)
	}
}
