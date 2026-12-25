package auth

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/labstack/echo/v5"
	"golang.org/x/oauth2"
)

const (
	CallbackRoute = "/api/auth/callback"
	LoginRoute    = "/api/auth/login"
	LogoutRoute   = "/api/auth/logout"
	MeRoute       = "/api/auth/me"

	stateCookieTTL = 10 * time.Minute
	stateSeparator = "|"
)

type Auth struct {
	settings func() Options
	provider *provider
	sessions *sessionManager
}

type User struct {
	Subject string
}

func New(settings func() Options) (*Auth, error) {
	normalized := func() Options {
		return settings().withDefaults()
	}
	if err := normalized().validate(); err != nil {
		return nil, err
	}

	auth := &Auth{
		settings: normalized,
		provider: &provider{settings: normalized},
		sessions: &sessionManager{settings: normalized},
	}

	if auth.Enabled() {
		auth.provider.warm()
	}

	return auth, nil
}

func (a *Auth) options() Options {
	if a == nil || a.settings == nil {
		return Options{}.withDefaults()
	}

	return a.settings()
}

func (a *Auth) Enabled() bool {
	if a == nil {
		return false
	}

	return a.options().Enabled
}

func (a *Auth) Middleware() echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			if !a.Enabled() {
				return next(c)
			}

			if _, err := a.Authenticate(c); err != nil {
				return echo.NewHTTPError(http.StatusUnauthorized, "Authentication required")
			}

			return next(c)
		}
	}
}

func (a *Auth) Authenticate(c *echo.Context) (*User, error) {
	return a.sessions.authenticate(c.Response(), c.Request())
}

func (a *Auth) StartSession(c *echo.Context, subject string) error {
	return a.sessions.start(c.Response(), subject)
}

func (a *Auth) ClearSession(c *echo.Context) {
	a.sessions.clear(c.Response())
}

func (a *Auth) StartLogin(c *echo.Context, redirect string) error {
	w, r := c.Response(), c.Request()
	opts := a.options()

	login, _, err := a.provider.oauthConfig(a.callbackURL(r, opts))
	if err != nil {
		return err
	}

	state := randomToken()
	verifier := oauth2.GenerateVerifier()

	value := state + stateSeparator + verifier
	if target := sanitizeRedirect(redirect); target != "/" {
		value += stateSeparator + target
	}

	a.clearLoginState(w, opts)
	http.SetCookie(w, newCookie(stateCookieName, value, int(stateCookieTTL.Seconds()), time.Time{}, opts.CookieSecure))

	return c.Redirect(http.StatusFound, login.AuthCodeURL(state, oauth2.S256ChallengeOption(verifier)))
}

func (a *Auth) HandleCallback(c *echo.Context) (*LoginResult, *LoginFailure) {
	w, r := c.Response(), c.Request()
	opts := a.options()

	if raw := r.URL.Query().Get("error"); raw != "" {
		return nil, &LoginFailure{Code: LoginErrorRejected, Cause: errors.New("provider reported " + raw)}
	}

	state, verifier, redirect, err := a.consumeLoginState(w, r, opts)
	if err != nil {
		return nil, &LoginFailure{Code: LoginErrorExpired, Cause: err}
	}

	if r.URL.Query().Get("state") != state {
		return nil, &LoginFailure{Code: LoginErrorExpired, Cause: ErrStateMismatch}
	}

	subject, err := a.provider.exchange(r.Context(), r.URL.Query().Get("code"), verifier, a.callbackURL(r, opts))
	if err != nil {
		return nil, &LoginFailure{Code: ClassifyLoginError(err), Cause: err}
	}

	if err := a.StartSession(c, subject); err != nil {
		return nil, &LoginFailure{Code: LoginErrorFailed, Cause: err}
	}

	return &LoginResult{Subject: subject, Redirect: redirect}, nil
}

type LoginResult struct {
	Subject  string
	Redirect string
}

type LoginFailure struct {
	Code  LoginError
	Cause error
}

func (a *Auth) consumeLoginState(w http.ResponseWriter, r *http.Request, opts Options) (state, verifier, redirect string, err error) {
	a.clearLoginState(w, opts)

	cookie, cookieErr := r.Cookie(stateCookieName)
	if cookieErr != nil {
		return "", "", "", ErrUnauthenticated
	}

	parts := strings.Split(cookie.Value, stateSeparator)
	if len(parts) < 2 || parts[0] == "" || parts[1] == "" {
		return "", "", "", ErrUnauthenticated
	}

	state, verifier, redirect = parts[0], parts[1], "/"
	if len(parts) > 2 && parts[2] != "" {
		redirect = sanitizeRedirect(parts[2])
	}

	return state, verifier, redirect, nil
}

func (a *Auth) clearLoginState(w http.ResponseWriter, opts Options) {
	http.SetCookie(w, newCookie(stateCookieName, "", -1, time.Time{}, opts.CookieSecure))
}

func (a *Auth) callbackURL(r *http.Request, opts Options) string {
	if opts.AppURL != "" {
		return strings.TrimSuffix(opts.AppURL, "/") + CallbackRoute
	}

	return scheme(r) + "://" + r.Host + CallbackRoute
}
