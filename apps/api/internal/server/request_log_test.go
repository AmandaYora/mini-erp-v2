package server

import (
	"bytes"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"mini-erp/internal/shared/apperror"
	"mini-erp/internal/shared/response"
)

// An internal error's hidden cause lands in the request log line (so a 500
// can be diagnosed) and never in the response body. The handler sits behind
// compress, as in the real chain, so the cause must cross its Unwrap.
func TestRequestLogCarriesInternalErrorCause(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&buf, nil))
	cause := errors.New("lock wait timeout on user_sessions")
	h := requestLog(log, compress(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		response.Fail(w, apperror.Internal(cause))
	})))

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/auth/refresh", nil))

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status %d, want 500", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "lock wait") {
		t.Fatalf("cause leaked to the client: %s", rec.Body.String())
	}
	if !strings.Contains(buf.String(), `"error":"lock wait timeout on user_sessions"`) {
		t.Fatalf("log line lacks the cause: %s", buf.String())
	}
}

// A refused request (4xx) has no hidden cause to log.
func TestRequestLogOmitsCauseForClientErrors(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&buf, nil))
	h := requestLog(log, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		response.Fail(w, apperror.InvalidCredentials())
	}))
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil))
	if strings.Contains(buf.String(), `"error"`) {
		t.Fatalf("4xx must not log an error cause: %s", buf.String())
	}
}
