package auth

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/labstack/echo/v5"
)

func sessionKeyForTest(t *testing.T) []byte {
	t.Helper()

	key, err := sessionKey(testOptions().ClientSecret)
	if err != nil {
		t.Fatalf("failed to derive session key: %v", err)
	}

	return key
}

func signForTest(t *testing.T, subject string, issuedAt, expiresAt time.Time) string {
	t.Helper()

	token, err := signSession(sessionKeyForTest(t), subject, issuedAt, expiresAt)
	if err != nil {
		t.Fatalf("failed to sign session: %v", err)
	}

	return token
}

func sessionFromRecorder(t *testing.T, rec *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()

	cookie := sessionCookieOf(t, rec.Result().Cookies())
	if cookie == nil {
		t.Fatal("expected a session cookie")
	}

	return cookie
}

func TestSessionManager_StartSetsSignedCookie(t *testing.T) {
	auth := newTestAuth(t)
	rec := httptest.NewRecorder()
	expiresBefore := time.Now().Add(testOptions().SessionTTL - time.Second)

	if err := auth.sessions.start(rec, "user-subject"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	cookie := sessionFromRecorder(t, rec)
	if !cookie.HttpOnly || cookie.SameSite != http.SameSiteLaxMode {
		t.Fatalf("expected an HttpOnly SameSite=Lax cookie, got %+v", cookie)
	}
	if cookie.Expires.Before(expiresBefore) {
		t.Fatalf("expected the cookie to expire around %v, got %v", expiresBefore, cookie.Expires)
	}

	user, err := auth.sessions.authenticate(httptest.NewRecorder(), &http.Request{
		Header: http.Header{echo.HeaderCookie: []string{SessionCookieName + "=" + cookie.Value}},
	})
	if err != nil || user.Subject != "user-subject" {
		t.Fatalf("expected the cookie to authenticate, got %v, %+v", err, user)
	}
}

func TestSessionManager_AuthenticateRejectsInvalidTokens(t *testing.T) {
	auth := newTestAuth(t)
	valid := startTestSession(t, auth, "user-subject")

	expired := signForTest(t, "user-subject", time.Now().Add(-2*time.Hour), time.Now().Add(-time.Hour))

	otherSecret := testOptions()
	otherSecret.ClientSecret = "another-secret"
	otherAuth, err := New(func() Options { return otherSecret })
	if err != nil {
		t.Fatalf("failed to create auth: %v", err)
	}
	foreign := startTestSession(t, otherAuth, "user-subject")

	cases := map[string]string{
		"missing cookie": "",
		"garbage":        "not-a-token",
		"expired":        expired,
		"other key":      foreign.Value,
		"tampered":       valid.Value[:len(valid.Value)-4] + "AAAA",
	}

	for name, token := range cases {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		if token != "" {
			req.AddCookie(&http.Cookie{Name: SessionCookieName, Value: token})
		}
		if _, err := auth.sessions.authenticate(httptest.NewRecorder(), req); !errors.Is(err, ErrUnauthenticated) {
			t.Errorf("%s: expected ErrUnauthenticated, got %v", name, err)
		}
	}
}

func TestSessionManager_RejectsTokenWithoutSubject(t *testing.T) {
	auth := newTestAuth(t)
	token := signForTest(t, "", time.Now(), time.Now().Add(time.Hour))

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(&http.Cookie{Name: SessionCookieName, Value: token})
	if _, err := auth.sessions.authenticate(httptest.NewRecorder(), req); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("expected ErrUnauthenticated, got %v", err)
	}
}

func TestSessionManager_RenewsPastHalfTTL(t *testing.T) {
	auth := newTestAuth(t)
	subject := "user-subject"
	token := signForTest(t, subject, time.Now().Add(-30*time.Minute), time.Now().Add(30*time.Minute))

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(&http.Cookie{Name: SessionCookieName, Value: token})
	rec := httptest.NewRecorder()

	if _, err := auth.sessions.authenticate(rec, req); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	renewed := sessionCookieOf(t, rec.Result().Cookies())
	if renewed == nil {
		t.Fatal("expected a renewed session cookie")
	}
	if !renewed.Expires.After(time.Now().Add(testOptions().SessionTTL - time.Minute)) {
		t.Fatalf("expected the renewed cookie to extend the session, got %v", renewed.Expires)
	}
}

func TestSessionManager_DoesNotRenewBeforeHalfTTL(t *testing.T) {
	auth := newTestAuth(t)
	token := signForTest(t, "user-subject", time.Now(), time.Now().Add(testOptions().SessionTTL))

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(&http.Cookie{Name: SessionCookieName, Value: token})
	rec := httptest.NewRecorder()

	if _, err := auth.sessions.authenticate(rec, req); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if renewed := sessionCookieOf(t, rec.Result().Cookies()); renewed != nil {
		t.Fatalf("expected no renewed cookie before half the TTL, got %+v", renewed)
	}
}

func TestSessionManager_ClearExpiresTheCookie(t *testing.T) {
	auth := newTestAuth(t)
	rec := httptest.NewRecorder()

	auth.sessions.clear(rec)

	cleared := sessionCookieOf(t, rec.Result().Cookies())
	if cleared == nil || cleared.MaxAge != -1 || cleared.Value != "" {
		t.Fatalf("expected an expired, empty cookie, got %+v", cleared)
	}
}

// A disabled instance still builds without credentials, so the signer must
// refuse to issue or accept a session instead of signing with an empty key.
func TestSessionManager_StartRequiresAKey(t *testing.T) {
	auth := disabledAuth(t)

	rec := httptest.NewRecorder()
	if err := auth.sessions.start(rec, "user-subject"); !errors.Is(err, ErrMissingOIDCFields) {
		t.Fatalf("expected ErrMissingOIDCFields, got %v", err)
	}
	if cookies := rec.Result().Cookies(); len(cookies) != 0 {
		t.Fatalf("expected no cookie, got %v", cookies)
	}
}

func TestSessionManager_AuthenticateRejectsWhenKeyIsEmpty(t *testing.T) {
	auth := disabledAuth(t)

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(&http.Cookie{Name: SessionCookieName, Value: strings.Repeat("a", 10)})
	if _, err := auth.sessions.authenticate(httptest.NewRecorder(), req); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("expected ErrUnauthenticated, got %v", err)
	}
}

func disabledAuth(t *testing.T) *Auth {
	t.Helper()

	auth, err := New(func() Options { return Options{} })
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	return auth
}

func TestSessionManager_FollowsReloadedTTL(t *testing.T) {
	opts := newReloadableOptions(testOptions())
	auth, err := New(opts.get)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	opts.set(func(o *Options) { o.SessionTTL = 2 * time.Hour })

	rec := httptest.NewRecorder()
	if err := auth.sessions.start(rec, "user-subject"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	cookie := sessionFromRecorder(t, rec)
	if !cookie.Expires.After(time.Now().Add(time.Hour)) {
		t.Fatalf("expected the cookie to follow the reloaded 2h TTL, got %v", cookie.Expires)
	}
}
