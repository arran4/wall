package wall

import (
	"bufio"
	"log/slog"
	"net"
	"net/http"
	"time"
)

type requestLogWriter struct {
	http.ResponseWriter
	status int
}

func (w *requestLogWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
func (w *requestLogWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
	w.ResponseWriter.WriteHeader(status)
}
func (w *requestLogWriter) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(p)
}
func (w *requestLogWriter) Flush() {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	_ = http.NewResponseController(w.ResponseWriter).Flush()
}
func (w *requestLogWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	conn, rw, e := http.NewResponseController(w.ResponseWriter).Hijack()
	if e == nil {
		w.status = http.StatusSwitchingProtocols
	}
	return conn, rw, e
}

// Log only the matched static route pattern, never arbitrary path or raw query,
// headers, body, cookies, OAuth codes, or agent credentials.
func logWallRequests(m *http.ServeMux, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, _ := randomID(8)
		w.Header().Set("X-Request-ID", id)
		out := &requestLogWriter{ResponseWriter: w}
		_, route := m.Handler(r)
		if route == "" {
			route = "unmatched"
		}
		method := r.Method
		switch method {
		case "GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS":
		default:
			method = "OTHER"
		}
		start := time.Now()
		defer func() {
			status := out.status
			if status == 0 {
				status = http.StatusOK
			}
			if route == "GET /healthz" && status == http.StatusOK {
				return
			}
			slog.Info("HTTP request", "request_id", id, "method", method, "path", route, "status", status, "duration_ms", time.Since(start).Milliseconds())
		}()
		next.ServeHTTP(out, r)
	})
}
