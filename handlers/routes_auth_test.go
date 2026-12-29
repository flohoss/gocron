package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/labstack/echo/v5"
	"github.com/spf13/viper"

	"github.com/flohoss/gocron/config"
	"github.com/flohoss/gocron/internal/auth"
)

func loadAuthConfig(t *testing.T, store *config.Store) {
	t.Helper()
	loadConfig(t, store, func(v *viper.Viper) {
		v.Set("auth.oidc.enabled", true)
		v.Set("auth.oidc.issuer_url", "https://sso.example.com")
		v.Set("auth.oidc.client_id", "gocron")
		v.Set("auth.oidc.client_secret", "test-signing-key")
	})
}

func setupRouter(t *testing.T, opts auth.Options) (*echo.Echo, *auth.Auth) {
	t.Helper()

	// The SPA fallback parses web/index.html relative to the working directory,
	// which is the package dir under go test but the repo root at runtime.
	chdirRepoRoot(t)

	cfg := config.NewStore("")
	if opts.Enabled {
		loadAuthConfig(t, cfg)
	} else {
		loadTestConfig(t, cfg)
	}

	authService, err := auth.New(func() auth.Options { return opts })
	if err != nil {
		t.Fatalf("failed to create auth: %v", err)
	}

	jh := NewJobHandler(&stubJobService{})
	ch := NewCommandHandler(&stubCommandsService{})
	ah := NewAuthHandler(authService)

	return NewRouter(cfg, authService, func(c *echo.Context) error { return c.NoContent(http.StatusOK) }, jh, ch, ah), authService
}

func setupRouterWithAuth(t *testing.T) (*echo.Echo, *auth.Auth) {
	t.Helper()

	return setupRouter(t, auth.Options{
		Enabled:      true,
		IssuerURL:    "https://sso.example.com",
		ClientID:     "gocron",
		ClientSecret: "test-secret",
	})
}

func startSessionCookie(t *testing.T, authService *auth.Auth) *http.Cookie {
	t.Helper()

	rec := httptest.NewRecorder()
	c := echo.New().NewContext(httptest.NewRequest(http.MethodGet, "/", nil), rec)
	if err := authService.StartSession(c, "user-subject"); err != nil {
		t.Fatalf("failed to start session: %v", err)
	}

	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name == auth.SessionCookieName {
			return cookie
		}
	}

	t.Fatal("expected a session cookie")
	return nil
}

func statusOf(e *echo.Echo, method, target string) int {
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, httptest.NewRequest(method, target, nil))
	return rec.Code
}

// The OIDC routes always exist so enabling SSO at runtime works without a
// restart, but with auth disabled they must behave like any unknown /api route
// rather than leaking a handshake.
func TestSetupRouter_WithoutAuth_DisablesTheOIDCHandshake(t *testing.T) {
	e, _ := setupRouter(t, auth.Options{})

	for _, path := range []string{"/api/auth/login", "/api/auth/callback?code=x&state=y"} {
		if got := statusOf(e, http.MethodGet, path); got != http.StatusNotFound {
			t.Errorf("%s = %d, want %d", path, got, http.StatusNotFound)
		}
	}
}

// With auth enabled only the data and execution API is protected. The SPA shell
// redirects to /login instead of being served, while assets, the OIDC handshake
// and the API docs stay public.
func TestSetupRouter_WithAuth_ProtectsOnlyTheDataAPI(t *testing.T) {
	e, _ := setupRouterWithAuth(t)

	cases := []struct {
		method string
		path   string
		want   int
	}{
		{method: http.MethodGet, path: "/api/jobs", want: http.StatusUnauthorized},
		{method: http.MethodPost, path: "/api/command", want: http.StatusUnauthorized},
		{method: http.MethodGet, path: "/api/events?stream=status", want: http.StatusUnauthorized},
		{method: http.MethodGet, path: "/api/openapi.json", want: http.StatusOK},
		{method: http.MethodGet, path: "/api/docs", want: http.StatusOK},
		{method: http.MethodGet, path: "/api/auth/callback?code=x&state=y", want: http.StatusFound},
		{method: http.MethodGet, path: "/health", want: http.StatusOK},
		{method: http.MethodGet, path: "/robots.txt", want: http.StatusOK},
		{method: http.MethodGet, path: "/", want: http.StatusFound},
		{method: http.MethodGet, path: "/jobs/some-job", want: http.StatusFound},
	}

	for _, tc := range cases {
		if got := statusOf(e, tc.method, tc.path); got != tc.want {
			t.Errorf("%s %s = %d, want %d", tc.method, tc.path, got, tc.want)
		}
	}
}

// Asset routes sit outside the session middleware: they must neither be
// redirected to /login nor answer 401. The exact status depends on whether a
// build is present, so only the bypass is asserted here.
func TestSetupRouter_WithAuth_ServesAssetsWithoutSession(t *testing.T) {
	e, _ := setupRouterWithAuth(t)

	for _, path := range []string{"/assets/app.js", "/static/site.webmanifest"} {
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))

		if rec.Code == http.StatusUnauthorized || rec.Code == http.StatusFound {
			t.Errorf("%s = %d, expected the asset route to bypass the session check", path, rec.Code)
		}
	}
}

func TestSetupRouter_WithAuth_RedirectsShellToProvider(t *testing.T) {
	e, _ := setupRouterWithAuth(t)

	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

	if location := rec.Header().Get(echo.HeaderLocation); location != "/login" {
		t.Fatalf("expected redirect to /login, got %q", location)
	}
}

// A deep link must land the user on the app once the session is established.
func TestSetupRouter_WithAuth_ServesShellWithValidSession(t *testing.T) {
	e, authService := setupRouterWithAuth(t)

	session := startSessionCookie(t, authService)

	req := httptest.NewRequest(http.MethodGet, "/jobs/some-job", nil)
	req.AddCookie(session)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected the shell to be served with a valid session, got %d", rec.Code)
	}
}

// The generated frontend client and the docs page need the session cookie scheme
// to be part of the published spec.
func TestSetupRouter_WithAuth_DocumentsSessionScheme(t *testing.T) {
	e, _ := setupRouterWithAuth(t)

	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/openapi.json", nil))

	spec := rec.Body.String()
	for _, expected := range []string{`"cookieAuth"`, `"in":"cookie"`, auth.SessionCookieName} {
		if !strings.Contains(spec, expected) {
			t.Errorf("expected %q in the OpenAPI spec", expected)
		}
	}
}

func authMe(t *testing.T, e *echo.Echo, cookie *http.Cookie) currentUserBody {
	t.Helper()

	req := httptest.NewRequest(http.MethodGet, auth.MeRoute, nil)
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected %d, got %d: %s", http.StatusOK, rec.Code, rec.Body.String())
	}

	var body currentUserBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("failed to decode current user response: %v", err)
	}
	return body
}

func TestSetupRouter_AuthMeReportsEnabledWithoutSession(t *testing.T) {
	e, _ := setupRouterWithAuth(t)

	body := authMe(t, e, nil)
	if !body.AuthEnabled {
		t.Fatal("expected auth_enabled to be true")
	}
	if body.Authenticated {
		t.Fatal("expected an unauthenticated response without a session")
	}
}

func TestSetupRouter_AuthMeReportsAuthenticatedSession(t *testing.T) {
	e, authService := setupRouterWithAuth(t)

	body := authMe(t, e, startSessionCookie(t, authService))
	if !body.AuthEnabled || !body.Authenticated {
		t.Fatalf("expected an authenticated session, got %+v", body)
	}
}

func TestSetupRouter_AuthMeReportsDisabledAuth(t *testing.T) {
	e, _ := setupRouter(t, auth.Options{})

	body := authMe(t, e, nil)
	if body.AuthEnabled || body.Authenticated {
		t.Fatalf("expected auth to be disabled, got %+v", body)
	}
}

func TestSetupRouter_LogoutClearsSessionAndRedirectsHome(t *testing.T) {
	e, authService := setupRouterWithAuth(t)
	session := startSessionCookie(t, authService)

	req := httptest.NewRequest(http.MethodPost, auth.LogoutRoute, nil)
	req.AddCookie(session)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected %d, got %d: %s", http.StatusOK, rec.Code, rec.Body.String())
	}

	var body logoutBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("failed to decode logout response: %v", err)
	}
	if body.Redirect != "/" {
		t.Fatalf("expected redirect /, got %q", body.Redirect)
	}

	var cleared bool
	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name == auth.SessionCookieName && cookie.MaxAge < 0 {
			cleared = true
		}
	}
	if !cleared {
		t.Fatal("expected the session cookie to be cleared")
	}
}

func chdirRepoRoot(t *testing.T) {
	t.Helper()

	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("failed to get working directory: %v", err)
	}

	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			break
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("failed to locate the repository root")
		}
		dir = parent
	}

	t.Chdir(dir)
}
