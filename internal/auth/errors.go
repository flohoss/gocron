package auth

import (
	"errors"
	"log/slog"
	"net/url"
)

var (
	ErrUnauthenticated     = errors.New("not authenticated")
	ErrProviderUnavailable = errors.New("identity provider is not reachable")
	ErrStateMismatch       = errors.New("callback state does not match the login state")
)

type LoginError string

const (
	LoginErrorRejected    LoginError = "rejected"
	LoginErrorExpired     LoginError = "expired"
	LoginErrorUnavailable LoginError = "unavailable"
	LoginErrorFailed      LoginError = "failed"

	loginQueryParam = "error"
)

func ClassifyLoginError(err error) LoginError {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, ErrProviderUnavailable):
		return LoginErrorUnavailable
	default:
		return LoginErrorFailed
	}
}

func LoginPageURL(code LoginError) string {
	login := url.URL{Path: LoginPagePath}
	if code != "" {
		login.RawQuery = url.Values{loginQueryParam: {string(code)}}.Encode()
	}

	return login.String()
}

func LogFailure(failure *LoginFailure) {
	if failure == nil {
		return
	}

	switch failure.Code {
	case LoginErrorRejected:
		slog.Warn("OIDC provider rejected login", "error", failure.Cause)
	case LoginErrorExpired:
		slog.Warn("OIDC login expired or state mismatch", "error", failure.Cause)
	case LoginErrorUnavailable:
		slog.Error("OIDC provider unavailable", "error", failure.Cause)
	default:
		slog.Error("OIDC login failed", "error", failure.Cause)
	}
}
