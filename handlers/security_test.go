package handlers

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSecurityHeadersAreSetOnAllResponses(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /ok", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })
	wrapped := SecurityHeaders(mux)
	for _, path := range []string{"/ok", "/missing"} {
		rr := httptest.NewRecorder()
		wrapped.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, path, nil))
		for _, key := range []string{"X-Content-Type-Options", "X-Frame-Options", "Referrer-Policy", "Content-Security-Policy", "Strict-Transport-Security"} {
			if rr.Header().Get(key) == "" {
				t.Errorf("%s missing for %s", key, path)
			}
		}
	}
}
func TestStructuredRequestLogOmitsRequestDataAndUsesRoutePattern(t *testing.T) {
	var output bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&output, nil))
	mux := http.NewServeMux()
	mux.HandleFunc("GET /users/{id}", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })
	wrapped := StructuredRequestLog(logger, mux)
	req := httptest.NewRequest(http.MethodGet, "/users/alice@example.com?token=secret-token", nil)
	rr := httptest.NewRecorder()
	wrapped.ServeHTTP(rr, req)
	line := output.String()
	if strings.Contains(line, "alice@example.com") || strings.Contains(line, "secret-token") || strings.Contains(line, "Authorization") {
		t.Fatalf("sensitive request details leaked to logs: %s", line)
	}
	if !strings.Contains(line, "/users/{id}") || !strings.Contains(line, "\"status\":204") {
		t.Fatalf("structured route/status missing: %s", line)
	}
}
