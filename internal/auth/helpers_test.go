package auth

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/labstack/echo/v5"
)

// switchingTransport routes requests to the active test server. Background
// provider warm-up goroutines outlive their test, so swapping the package
// global http.DefaultTransport per test races with their in-flight discovery.
type switchingTransport struct {
	mu     sync.RWMutex
	active http.RoundTripper
}

var testTransport = &switchingTransport{}

func (t *switchingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	t.mu.RLock()
	active := t.active
	t.mu.RUnlock()

	if active == nil {
		return nil, errors.New("no test server available")
	}
	return active.RoundTrip(req)
}

func (t *switchingTransport) set(transport http.RoundTripper) {
	t.mu.Lock()
	defer t.mu.Unlock()

	t.active = transport
}

func (t *switchingTransport) clear(transport http.RoundTripper) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if t.active == transport {
		t.active = nil
	}
}

func TestMain(m *testing.M) {
	http.DefaultTransport = testTransport

	// A leaked provider warm-up goroutine may still be reading the global
	// transport when tests finish, so it is left installed until the binary exits.
	os.Exit(m.Run())
}

func testOptions() Options {
	return Options{
		Enabled:      true,
		IssuerURL:    "https://sso.example.com",
		ClientID:     "test-client",
		ClientSecret: "test-secret",
		SessionTTL:   time.Hour,
	}
}

// reloadableOptions mimics the production config Store: the background
// provider warm-up reads the options while a test simulates a config reload.
type reloadableOptions struct {
	mu   sync.Mutex
	opts Options
}

func newReloadableOptions(opts Options) *reloadableOptions {
	return &reloadableOptions{opts: opts}
}

func (r *reloadableOptions) get() Options {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.opts
}

func (r *reloadableOptions) set(update func(*Options)) {
	r.mu.Lock()
	defer r.mu.Unlock()

	update(&r.opts)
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
