package oauthmeta

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ncecere/open-mcp-portal/internal/upstream"
)

func TestRegisterErrorStatusAndDescription(t *testing.T) {
	t.Run("non-JSON 403 preserves HTTP status instead of invalid_response", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte("<html>Forbidden</html>"))
		}))
		defer srv.Close()
		f := &Fetcher{Client: &upstream.Client{AllowPrivate: true}}
		_, err := f.Register(context.Background(), srv.URL, RegistrationRequest{ClientName: "test"})
		var re *RegistrationError
		if !errors.As(err, &re) {
			t.Fatalf("expected RegistrationError, got %v", err)
		}
		if re.Code != "http_error" || re.Status != http.StatusForbidden {
			t.Fatalf("got code=%q status=%d, want http_error/403", re.Code, re.Status)
		}
	})

	t.Run("JSON 403 preserves sanitized bounded error_description", func(t *testing.T) {
		longDesc := "Dynamic client registration\n\x00is not supported. " + strings.Repeat("a", 400)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":"registration_not_supported","error_description":"` + strings.ReplaceAll(strings.ReplaceAll(longDesc, "\n", `\n`), "\x00", `\u0000`) + `"}`))
		}))
		defer srv.Close()
		f := &Fetcher{Client: &upstream.Client{AllowPrivate: true}}
		_, err := f.Register(context.Background(), srv.URL, RegistrationRequest{ClientName: "test"})
		var re *RegistrationError
		if !errors.As(err, &re) {
			t.Fatalf("expected RegistrationError, got %v", err)
		}
		if re.Code != "registration_not_supported" || re.Status != http.StatusForbidden {
			t.Fatalf("got code=%q status=%d", re.Code, re.Status)
		}
		if strings.ContainsAny(re.Description, "\x00\n\r") {
			t.Fatalf("control chars leaked into description: %q", re.Description)
		}
		if len(re.Description) > maxRegistrationDescription || !strings.HasPrefix(re.Description, "Dynamic client registration is not supported.") {
			t.Fatalf("unexpected description: %q", re.Description)
		}
	})
}
