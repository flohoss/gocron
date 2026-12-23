package auth

import (
	"errors"
	"time"
)

const (
	DefaultSessionTTL = 24 * time.Hour

	SessionCookieName = "gocron_session"
	stateCookieName   = "gocron_oidc_state"

	LoginPagePath = "/login"
)

type Options struct {
	Enabled      bool
	IssuerURL    string
	ClientID     string
	ClientSecret string
	SessionTTL   time.Duration
	CookieSecure bool
	AppURL       string
}

var ErrMissingOIDCFields = errors.New("sso configuration error: issuer_url, client_id and client_secret are required when SSO is enabled")
