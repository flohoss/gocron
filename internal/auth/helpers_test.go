package auth

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/labstack/echo/v5"
)

func testOptions() Options {
	return Options{
		Enabled:      true,
		IssuerURL:    "https://sso.example.com",
		ClientID:     "test-client",
		ClientSecret: "test-secret",
		SessionTTL:   time.Hour,
	}
}

func newTestAuth(t *testing.T) *Auth {
	t.Helper()

	auth, err := New(func() Options { return testOptions() })
	if err != nil {
		t.Fatalf("failed to create auth: %v", err)
	}

	return auth
}

func newTestContext(method, target string) (*httptest.ResponseRecorder, *http.Request) {
	req := httptest.NewRequest(method, target, nil)
	rec := httptest.NewRecorder()

	return rec, req
}

func echoContext(rec *httptest.ResponseRecorder, req *http.Request) *echo.Context {
	router := echo.New()
	c := router.NewContext(req, rec)

	return c
}

func serveMiddleware(auth *Auth, rec *httptest.ResponseRecorder, req *http.Request) *httptest.ResponseRecorder {
	router := echo.New()
	router.Use(auth.Middleware())
	router.GET("/*", func(c *echo.Context) error {
		return c.NoContent(http.StatusOK)
	})
	router.ServeHTTP(rec, req)

	return rec
}

func cookieNamed(t *testing.T, cookies []*http.Cookie, name string) *http.Cookie {
	t.Helper()

	var found *http.Cookie
	for _, cookie := range cookies {
		if cookie.Name == name {
			found = cookie
		}
	}

	return found
}

func stateCookieOf(t *testing.T, cookies []*http.Cookie) *http.Cookie {
	t.Helper()

	return cookieNamed(t, cookies, stateCookieName)
}

func sessionCookieOf(t *testing.T, cookies []*http.Cookie) *http.Cookie {
	t.Helper()

	return cookieNamed(t, cookies, SessionCookieName)
}

func startTestSession(t *testing.T, auth *Auth, subject string) *http.Cookie {
	t.Helper()

	rec := httptest.NewRecorder()
	if err := auth.sessions.start(rec, subject); err != nil {
		t.Fatalf("failed to start a session: %v", err)
	}

	cookie := sessionCookieOf(t, rec.Result().Cookies())
	if cookie == nil {
		t.Fatal("expected a session cookie")
	}

	return cookie
}

func handleCallback(auth *Auth, target string) (*LoginResult, *LoginFailure) {
	req := httptest.NewRequest(http.MethodGet, target, nil)

	return auth.HandleCallback(echoContext(httptest.NewRecorder(), req))
}

func handleCallbackWithCookie(auth *Auth, target, stateValue string) (*LoginResult, *LoginFailure) {
	req := httptest.NewRequest(http.MethodGet, target, nil)
	req.AddCookie(&http.Cookie{Name: stateCookieName, Value: stateValue})

	return auth.HandleCallback(echoContext(httptest.NewRecorder(), req))
}

func (p *provider) isResolved() bool {
	p.mu.Lock()
	defer p.mu.Unlock()

	return p.state != nil
}

func requestWithStateCookie(value string) *http.Request {
	req := httptest.NewRequest(http.MethodGet, CallbackRoute, nil)
	req.AddCookie(&http.Cookie{Name: stateCookieName, Value: value})

	return req
}
