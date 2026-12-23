package auth

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestScheme_PrefersForwardedProto(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "http://app.test/", nil)
	req.Header.Set("X-Forwarded-Proto", "https")

	if got := scheme(req); got != "https" {
		t.Fatalf("scheme() = %q, want %q", got, "https")
	}
}

func TestScheme_UsesTLSState(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "https://app.test/", nil)

	if got := scheme(req); got != "https" {
		t.Fatalf("scheme() = %q, want %q", got, "https")
	}
}

func TestScheme_FallsBackToHTTP(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "http://app.test/", nil)

	if got := scheme(req); got != "http" {
		t.Fatalf("scheme() = %q, want %q", got, "http")
	}
}
