package wall

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
)

func browserErrorMessage(status int) string {
	switch status {
	case http.StatusBadRequest:
		return "Check the submitted details and try again."
	case http.StatusUnauthorized:
		return "Sign in again to continue."
	case http.StatusForbidden:
		return "This request is not allowed. Reload Wall before trying again."
	case http.StatusNotFound:
		return "This page or record is unavailable. Return to the inbox."
	case http.StatusMethodNotAllowed:
		return "This action is not available for this address."
	case http.StatusConflict:
		return "The record changed or the action conflicts. Reload and review before trying again."
	case http.StatusRequestEntityTooLarge:
		return "The submitted data is too large. Reduce the size and try again."
	case http.StatusUnprocessableEntity:
		return "The submitted details cannot be applied. Review and try again."
	case http.StatusInsufficientStorage:
		return "Insufficient available disk space for attachments. Free storage and retry; draft remains unsent."
	case http.StatusTooManyRequests:
		return "Too many attempts. Wait a moment and try again."
	default:
		return "Wall could not complete this request. Try again later."
	}
}

func (a *App) browserError(w http.ResponseWriter, r *http.Request, status int, message string) {
	if message == "" {
		message = browserErrorMessage(status)
	}
	title := http.StatusText(status)
	if title == "" {
		title = "Request failed"
	}
	data := pageData{Title: fmt.Sprintf("%d · %s", status, title), View: "error", Error: message, ErrorStatus: status}
	if s, e := a.session(r); e == nil {
		data.CSRF = s.CSRF
	}
	a.drawStatus(w, r, data, status)
}

func (a *App) browserFail(w http.ResponseWriter, r *http.Request, e error) {
	if errors.Is(e, ErrPostBodyLimit) {
		a.browserError(w, r, http.StatusRequestEntityTooLarge, fmt.Sprintf("Comment text exceeds the configured maximum of %d UTF-8 bytes.", a.cfg.MaxPostBytes))
		return
	}
	if errors.Is(e, ErrOpenActions) {
		a.browserError(w, r, http.StatusConflict, "Resolve the remaining actionable comments before completing the card.")
		return
	}
	status := errorStatus(e)
	if status == 500 {
		slog.Error("request failed", "error", e)
	}
	// Domain errors can wrap storage details. Render only reviewed messages.
	a.browserError(w, r, status, "")
}

func (a *App) browserFormError(w http.ResponseWriter, r *http.Request, e error) {
	var max *http.MaxBytesError
	if errors.As(e, &max) {
		a.browserError(w, r, http.StatusRequestEntityTooLarge, "")
		return
	}
	a.browserError(w, r, http.StatusBadRequest, "The form could not be read. Reload and try again.")
}

func protocolPath(path string) bool {
	return strings.HasPrefix(path, "/.well-known/") || path == "/oauth/token" || path == "/oauth/register" || path == "/oauth/revoke" || path == "/mcp" || strings.HasPrefix(path, "/mcp/") || path == "/healthz" || path == "/ws" || strings.HasPrefix(path, "/images/") || strings.HasPrefix(path, "/attachments/") || strings.HasPrefix(path, "/attachment-staging/") || strings.HasPrefix(path, "/assets/") || strings.HasPrefix(path, "/api/")
}

// ServeMux's unmatched-route handlers send 404/405 themselves. Replace only
// those browser responses while preserving its status and Allow header, never
// wrapping registered protocol handlers or interfering with WebSocket upgrades.
type browserRouteWriter struct {
	http.ResponseWriter
	app     *App
	request *http.Request
	handled bool
}

func (w *browserRouteWriter) WriteHeader(status int) {
	if status == http.StatusNotFound || status == http.StatusMethodNotAllowed {
		w.handled = true
		w.app.browserError(w.ResponseWriter, w.request, status, "")
		return
	}
	w.ResponseWriter.WriteHeader(status)
}
func (w *browserRouteWriter) Write(b []byte) (int, error) {
	if w.handled {
		return len(b), nil
	}
	return w.ResponseWriter.Write(b)
}
