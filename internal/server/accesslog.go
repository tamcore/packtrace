package server

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"regexp"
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

var linkInPath = regexp.MustCompile(linkPath + `+[^/?]+`)

// loggable hides the secret of a public report in an address, because it is the only key to the report.
func loggable(address string) string { return linkInPath.ReplaceAllString(address, linkPath+"…") }

// AccessLog logs the path without its query.
func AccessLog(log *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isProbe(r) {
			next.ServeHTTP(w, r)
			return
		}
		attrs, t := &[]slog.Attr{}, &trace{}
		ctx := context.WithValue(r.Context(), logAttrsKey{}, attrs)
		r = r.WithContext(context.WithValue(ctx, traceKey{}, t))
		rec := &recorder{ResponseWriter: w}
		start := time.Now()
		abort := guard(rec, r, next)
		status := rec.status
		if t.canceled && len(t.causes) == 0 {
			status = statusClientClosed
		}
		if t.crashed || status >= http.StatusInternalServerError {
			logFailure(log, r, status, t)
		}
		all := make([]slog.Attr, 0, 14+len(*attrs))
		all = append(all,
			slog.String("method", r.Method),
			slog.String("path", loggable(r.URL.Path)),
			slog.Int("status", status),
			slog.Int("bytes", rec.bytes),
			slog.Int64("duration_ms", time.Since(start).Milliseconds()),
			slog.String("proto", r.Proto),
			slog.Int64("content_length", r.ContentLength),
		)
		if t.id != "" {
			all = append(all, slog.String("session", t.id))
		}
		all = appendClient(all, r)
		log.LogAttrs(r.Context(), slog.LevelInfo, "request", append(all, *attrs...)...)
		if abort {
			panic(http.ErrAbortHandler)
		}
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
		{"referer", loggable(r.Referer())},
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
