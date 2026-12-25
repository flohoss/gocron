package auth

import (
	"bytes"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/coreos/go-oidc/v3/oidc/oidctest"
	"github.com/labstack/echo/v5"
	"golang.org/x/oauth2"
)

func newOIDCServer(t *testing.T) *httptest.Server {
	t.Helper()

	oidcServer := &oidctest.Server{}
	server := httptest.NewTestServer(t, oidcServer)
	installDefaultTransport(t, server)
	oidcServer.SetIssuer(server.URL)

	return server
}

func TestNew_DisabledAuthenticatesNothing(t *testing.T) {
	auth, err := New(func() Options { return Options{} })
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if r, req := newTestContext(http.MethodGet, "/anything"); serveMiddleware(auth, r, req).Code != http.StatusOK {
		t.Fatal("expected open access while disabled")
	}
}

func TestNew_RequiresProviderFieldsWhenEnabled(t *testing.T) {
	opts := testOptions()
	opts.ClientSecret = ""

	if _, err := New(func() Options { return opts }); !errors.Is(err, ErrMissingOIDCFields) {
		t.Fatalf("expected ErrMissingOIDCFields, got %v", err)
	}
}

func TestNew_DefaultsSessionTTL(t *testing.T) {
	opts := testOptions()
	opts.SessionTTL = 0

	built, err := New(func() Options { return opts })
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if built.options().SessionTTL != DefaultSessionTTL {
		t.Fatalf("SessionTTL = %v, want %v", built.options().SessionTTL, DefaultSessionTTL)
	}
}

func TestStartLogin_RedirectsToProviderWithStateCookie(t *testing.T) {
	server := newOIDCServer(t)
	auth := newTestAuthForProvider(t, server)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/auth/login", nil)

	if err := auth.StartLogin(echoContext(rec, req), "/after/login"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if rec.Code != http.StatusFound {
		t.Fatalf("expected a redirect, got %d", rec.Code)
	}

	location := rec.Header().Get(echo.HeaderLocation)
	if !strings.HasPrefix(location, server.URL+"/auth?") {
		t.Fatalf("expected a redirect to the provider, got %q", location)
	}
	if !strings.Contains(location, "code_challenge_method=S256") {
		t.Fatal("expected a S256 code challenge")
	}

	stateCookie := stateCookieOf(t, rec.Result().Cookies())
	if stateCookie.MaxAge != int(stateCookieTTL.Seconds()) {
		t.Fatalf("expected a short-lived state cookie, got %d", stateCookie.MaxAge)
	}
	if !stateCookie.HttpOnly {
		t.Fatal("expected the state cookie to be HttpOnly")
	}

	parts := strings.Split(stateCookie.Value, stateSeparator)
	if len(parts) != 3 || parts[0] == "" || parts[1] == "" || parts[2] != "/after/login" {
		t.Fatalf("expected state|verifier|redirect, got %q", stateCookie.Value)
	}

	// oauth2 appends the redirect_uri at the front, producing
	// auth?redirect_uri=...&client_id=...; only param presence and values matter.
	u, err := url.Parse(location)
	if err != nil {
		t.Fatalf("failed to parse the provider redirect %q: %v", location, err)
	}

	query := u.Query()
	if query.Get("client_id") != testOptions().ClientID {
		t.Errorf("client_id = %q", query.Get("client_id"))
	}
	if query.Get("redirect_uri") != "http://example.com"+CallbackRoute {
		t.Errorf("redirect_uri = %q", query.Get("redirect_uri"))
	}
	if query.Get("response_type") != "code" {
		t.Errorf("response_type = %q", query.Get("response_type"))
	}
	if query.Get("scope") != "openid" {
		t.Errorf("scope = %q", query.Get("scope"))
	}
	if query.Get("state") != parts[0] {
		t.Errorf("state = %q, want the cookie state", query.Get("state"))
	}
	if query.Get("code_challenge") != oauth2.S256ChallengeFromVerifier(parts[1]) {
		t.Errorf("code_challenge = %q, want the S256 challenge of the cookie verifier", query.Get("code_challenge"))
	}
	if query.Get("code_challenge_method") != "S256" {
		t.Errorf("code_challenge_method = %q", query.Get("code_challenge_method"))
	}
}

func TestStartLogin_OmitsTheRedirectSegmentWithoutATarget(t *testing.T) {
	server := newOIDCServer(t)
	auth := newTestAuthForProvider(t, server)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/auth/login", nil)

	if err := auth.StartLogin(echoContext(rec, req), ""); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if got := strings.Count(stateCookieOf(t, rec.Result().Cookies()).Value, stateSeparator); got != 1 {
		t.Fatalf("expected state|verifier only, got %d separators", got)
	}
}

func TestStartLogin_FailsWhenProviderUnavailable(t *testing.T) {
	auth := newTestAuth(t)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/auth/login", nil)

	if err := auth.StartLogin(echoContext(rec, req), "/"); !errors.Is(err, ErrProviderUnavailable) {
		t.Fatalf("expected ErrProviderUnavailable, got %v", err)
	}
}

// The handoff target has to survive the provider round trip inside the state
// cookie and be rejected unless it is a site-relative path.
func TestStartLogin_SanitizesTheRedirectTarget(t *testing.T) {
	server := newOIDCServer(t)
	auth := newTestAuthForProvider(t, server)

	for raw, want := range map[string]string{
		"https://evil.example.com": "/",
		"/jobs/1":                  "/jobs/1",
		"/x\r\nSet-Cookie: p=1":    "/",
	} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/auth/login", nil)

		if err := auth.StartLogin(echoContext(rec, req), raw); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		value := stateCookieOf(t, rec.Result().Cookies()).Value
		parts := strings.Split(value, stateSeparator)
		got := "/"
		if len(parts) > 2 {
			got = parts[2]
		}
		if got != want {
			t.Errorf("StartLogin(%q) stored %q, want %q", raw, got, want)
		}
	}
}

func TestMiddleware_RejectsMissingCookie(t *testing.T) {
	auth := newTestAuth(t)

	rec := serveMiddleware(auth, httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", rec.Code)
	}
}

func TestMiddleware_AcceptsAnAuthenticatedRequest(t *testing.T) {
	auth := newTestAuth(t)

	cookie := startTestSession(t, auth, "user-subject")

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(cookie)

	if got := serveMiddleware(auth, httptest.NewRecorder(), req).Code; got != http.StatusOK {
		t.Fatalf("expected 200 for an authenticated request, got %d", got)
	}
}

func TestMiddleware_PassesThroughWhenDisabled(t *testing.T) {
	auth, err := New(func() Options { return Options{} })
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if got := serveMiddleware(auth, httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil)).Code; got != http.StatusOK {
		t.Fatalf("expected 200 while disabled, got %d", got)
	}
}

func TestHandleCallback_RejectsProviderReportedError(t *testing.T) {
	auth := newTestAuth(t)

	result, failure := handleCallback(auth, "/api/auth/callback?error=access_denied")
	if result != nil || failure == nil || failure.Code != LoginErrorRejected {
		t.Fatalf("unexpected failure: %+v, %+v", result, failure)
	}
}

func TestHandleCallback_RejectsStateMismatch(t *testing.T) {
	auth := newTestAuth(t)

	result, failure := handleCallbackWithCookie(auth, "/api/auth/callback?code=user-123&state=other", "expected|verifier")
	if result != nil || failure == nil || failure.Code != LoginErrorExpired {
		t.Fatalf("unexpected failure: %+v, %+v", result, failure)
	}
	if !errors.Is(failure.Cause, ErrStateMismatch) {
		t.Fatalf("expected ErrStateMismatch, got %v", failure.Cause)
	}
}

func TestHandleCallback_ClassifiesExchangeFailures(t *testing.T) {
	server := newFakeProvider(t)
	auth := newTestAuthForProvider(t, server)

	result, failure := handleCallbackWithCookie(auth,
		server.URL+"/api/auth/callback?code=no-id-token&state=any", "any|verifier")
	if result != nil || failure == nil || failure.Code != LoginErrorFailed {
		t.Fatalf("unexpected failure: %+v, %+v", result, failure)
	}
}

func TestHandleCallback_StartsTheSession(t *testing.T) {
	server := newFakeProvider(t)
	auth := newTestAuthForProvider(t, server)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, server.URL+CallbackRoute+"?code=user-123&state=state-value", nil)
	req.AddCookie(&http.Cookie{Name: stateCookieName, Value: "state-value|verifier|/jobs/1"})

	result, failure := auth.HandleCallback(echoContext(rec, req))
	if failure != nil {
		t.Fatalf("unexpected failure: %v", failure.Cause)
	}
	if result.Subject != "user-123" || result.Redirect != "/jobs/1" {
		t.Fatalf("unexpected result: %+v", result)
	}

	session := sessionCookieOf(t, rec.Result().Cookies())
	if session == nil {
		t.Fatal("expected a session cookie after the callback")
	}

	authenticated := httptest.NewRequest(http.MethodGet, "/", nil)
	authenticated.AddCookie(session)
	if user, err := auth.Authenticate(echoContext(httptest.NewRecorder(), authenticated)); err != nil || user.Subject != "user-123" {
		t.Fatalf("expected a valid session, got %v", err)
	}
}

func TestHandleCallback_PreservesSessionWhenProviderResolvesLate(t *testing.T) {
	server := newFakeProvider(t)
	auth := newTestAuthForProvider(t, server)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, server.URL+CallbackRoute+"?code=user-123&state=state-value", nil)
	req.AddCookie(&http.Cookie{Name: stateCookieName, Value: "state-value|verifier"})

	result, failure := auth.HandleCallback(echoContext(rec, req))
	if failure != nil {
		t.Fatalf("unexpected failure: %v", failure.Cause)
	}
	if result.Redirect != "/" {
		t.Fatalf("Redirect = %q, want the fallback", result.Redirect)
	}

	session := sessionCookieOf(t, rec.Result().Cookies())
	if session == nil || session.MaxAge != 0 {
		t.Fatalf("expected a persistent session cookie, got %+v", session)
	}
}

func TestAuthenticate_RejectsMissingOrUnknownSession(t *testing.T) {
	auth := newTestAuth(t)

	withoutCookie := httptest.NewRequest(http.MethodGet, "/", nil)
	if _, err := auth.Authenticate(echoContext(httptest.NewRecorder(), withoutCookie)); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("expected ErrUnauthenticated without a cookie, got %v", err)
	}

	unknown := httptest.NewRequest(http.MethodGet, "/", nil)
	unknown.AddCookie(&http.Cookie{Name: SessionCookieName, Value: "unknown"})
	if _, err := auth.Authenticate(echoContext(httptest.NewRecorder(), unknown)); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("expected ErrUnauthenticated for an unknown session, got %v", err)
	}
}

func TestClearSession_ExpiresTheCookie(t *testing.T) {
	auth := newTestAuth(t)

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()

	auth.ClearSession(echoContext(rec, req))

	expired := sessionCookieOf(t, rec.Result().Cookies())
	if expired == nil || expired.MaxAge != -1 {
		t.Fatalf("expected ClearSession to expire the cookie, got %+v", expired)
	}
}

func TestHandleCallback_RejectsMalformedStateCookies(t *testing.T) {
	auth := newTestAuth(t)

	for _, value := range []string{"", "only", "|verifier", "state|"} {
		_, _, _, err := auth.consumeLoginState(httptest.NewRecorder(), requestWithStateCookie(value), auth.options())
		if !errors.Is(err, ErrUnauthenticated) {
			t.Errorf("expected ErrUnauthenticated for the state cookie %q, got %v", value, err)
		}
	}
}

func TestLogFailure_CoversEveryCode(t *testing.T) {
	var buffer bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buffer, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })

	for _, failure := range []*LoginFailure{
		{Code: LoginErrorRejected, Cause: errors.New("provider said no")},
		{Code: LoginErrorExpired, Cause: ErrStateMismatch},
		{Code: LoginErrorUnavailable, Cause: ErrProviderUnavailable},
		{Code: LoginErrorFailed, Cause: errors.New("boom")},
	} {
		LogFailure(failure)
	}
	LogFailure(nil)

	logged := buffer.String()
	for _, want := range []string{
		"level=WARN msg=\"OIDC provider rejected login\"",
		"level=WARN msg=\"OIDC login expired or state mismatch\"",
		"level=ERROR msg=\"OIDC provider unavailable\"",
		"level=ERROR msg=\"OIDC login failed\"",
	} {
		if !strings.Contains(logged, want) {
			t.Errorf("expected %q in the log output", want)
		}
	}
}

func TestClassifyLoginError(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want LoginError
	}{
		{name: "success", err: nil, want: ""},
		{name: "provider unavailable", err: ErrProviderUnavailable, want: LoginErrorUnavailable},
		{name: "wrapped provider unavailable", err: fmt.Errorf("discovery: %w", ErrProviderUnavailable), want: LoginErrorUnavailable},
		{name: "anything else", err: errors.New("boom"), want: LoginErrorFailed},
	}

	for _, tc := range cases {
		if got := ClassifyLoginError(tc.err); got != tc.want {
			t.Errorf("%s: ClassifyLoginError(%v) = %q, want %q", tc.name, tc.err, got, tc.want)
		}
	}
}

func TestLoginPageURL_BuildsErrorQuery(t *testing.T) {
	if got := LoginPageURL(""); got != "/login" {
		t.Fatalf("LoginPageURL(\"\") = %q", got)
	}
	if got := LoginPageURL(LoginErrorExpired); got != "/login?error=expired" {
		t.Fatalf("LoginPageURL(expired) = %q", got)
	}
}

func TestCallbackURL_PrefersAppURL(t *testing.T) {
	opts := testOptions()
	opts.AppURL = "https://app.example.com/"

	auth, err := New(func() Options { return opts })
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	rec, req := newTestContext(http.MethodGet, "http://internal:8156/api/auth/login")

	if got, want := auth.callbackURL(echoContext(rec, req), auth.options()), "https://app.example.com/api/auth/callback"; got != want {
		t.Fatalf("callbackURL() = %q, want %q", got, want)
	}
}

func TestCallbackURL_DerivesFromRequest(t *testing.T) {
	auth := newTestAuth(t)

	rec, req := newTestContext(http.MethodGet, "http://app.example.com:8156/api/auth/login")
	// Echo trusts forwarding headers only from loopback, link-local and private peers.
	req.RemoteAddr = "127.0.0.1:54321"
	req.Header.Set("X-Forwarded-Proto", "https")

	if got, want := auth.callbackURL(echoContext(rec, req), auth.options()), "https://app.example.com:8156/api/auth/callback"; got != want {
		t.Fatalf("callbackURL() = %q, want %q", got, want)
	}
}

func TestEnabled_ToleratesNilReceiver(t *testing.T) {
	var auth *Auth

	if auth.Enabled() {
		t.Fatal("expected a nil Auth to be disabled")
	}
}

// Every auth setting is read at request time, so toggling SSO and changing the
// provider credentials only needs a config reload, not a restart.
func TestEnabled_FollowsSettings(t *testing.T) {
	opts := testOptions()
	opts.Enabled = false
	auth, err := New(func() Options { return opts })
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if auth.Enabled() {
		t.Fatal("expected auth to be disabled")
	}

	opts.Enabled = true
	if !auth.Enabled() {
		t.Fatal("expected auth to be enabled after the reload")
	}
}

func TestHandleCallback_FollowsReloadedClientSecret(t *testing.T) {
	server := newFakeProvider(t)
	opts := testOptions()
	opts.IssuerURL = server.URL

	auth, err := New(func() Options { return opts })
	if err != nil {
		t.Fatalf("failed to create auth: %v", err)
	}

	oldCookie := startTestSession(t, auth, "user-subject")

	opts.ClientSecret = "rotated-secret"
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(oldCookie)
	if _, err := auth.Authenticate(echoContext(httptest.NewRecorder(), req)); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("expected a rotated secret to reject old cookies, got %v", err)
	}

	rec := httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(startTestSession(t, auth, "user-subject"))
	if _, err := auth.Authenticate(echoContext(rec, req)); err != nil {
		t.Fatalf("expected a session signed with the reloaded secret to authenticate, got %v", err)
	}
}
