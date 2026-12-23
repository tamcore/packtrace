package server

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"time"
)

type logAttrsKey struct{}

type recorder struct {
	http.ResponseWriter
	status, bytes int
}

func (r *recorder) WriteHeader(code int) {
	if r.status == 0 {
		r.status = code
	}
	r.ResponseWriter.WriteHeader(code)
}

func (r *recorder) Write(b []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	n, err := r.ResponseWriter.Write(b)
	r.bytes += n
	return n, err
}

func (r *recorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

// AccessLog logs the route pattern instead of the raw path, so report IDs and queries stay out.
func AccessLog(log *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" || r.URL.Path == "/readyz" {
			next.ServeHTTP(w, r)
			return
		}
		attrs := &[]slog.Attr{}
		r = r.WithContext(context.WithValue(r.Context(), logAttrsKey{}, attrs))
		rec := &recorder{ResponseWriter: w}
		start := time.Now()
		next.ServeHTTP(rec, r)
		route := r.Pattern
		if route == "" {
			route = "unmatched"
		}
		all := make([]slog.Attr, 0, 13+len(*attrs))
		all = append(all,
			slog.String("method", r.Method),
			slog.String("route", route),
			slog.Int("status", rec.status),
			slog.Int("bytes", rec.bytes),
			slog.Int64("duration_ms", time.Since(start).Milliseconds()),
			slog.String("proto", r.Proto),
			slog.Int64("content_length", r.ContentLength),
		)
		all = appendClient(all, r)
		log.LogAttrs(r.Context(), slog.LevelInfo, "request", append(all, *attrs...)...)
	})
}

func appendClient(attrs []slog.Attr, r *http.Request) []slog.Attr {
	ip, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		ip = r.RemoteAddr
	}
	for _, kv := range [...][2]string{
		{"remote_ip", ip},
		{"x_forwarded_for", r.Header.Get("X-Forwarded-For")},
		{"x_real_ip", r.Header.Get("X-Real-IP")},
		{"host", r.Host},
		{"user_agent", r.UserAgent()},
		{"referer", r.Referer()},
	} {
		if kv[1] != "" {
			attrs = append(attrs, slog.String(kv[0], kv[1]))
		}
	}
	return attrs
}

func annotate(r *http.Request, attrs ...slog.Attr) {
	if p, ok := r.Context().Value(logAttrsKey{}).(*[]slog.Attr); ok {
		*p = append(*p, attrs...)
	}
}
