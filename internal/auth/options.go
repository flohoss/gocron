package auth

import (
	"errors"
	"time"
)

const (
	DefaultSessionTTL = 4 * time.Hour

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

func (o Options) withDefaults() Options {
	if o.SessionTTL <= 0 {
		o.SessionTTL = DefaultSessionTTL
	}

	return o
}

func (o Options) validate() error {
	if o.Enabled && (o.IssuerURL == "" || o.ClientID == "" || o.ClientSecret == "") {
		return ErrMissingOIDCFields
	}

	return nil
}
