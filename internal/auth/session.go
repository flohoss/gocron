package auth

import (
	"crypto/hkdf"
	"crypto/sha256"
	"log/slog"
	"net/http"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const (
	sessionKeyInfo = "gocron session signing key"
	sessionKeySize = 32
)

type sessionManager struct {
	settings func() Options
}

func newSessionManager(settings func() Options) *sessionManager {
	return &sessionManager{settings: settings}
}

func (s *sessionManager) start(w http.ResponseWriter, subject string) error {
	opts := s.settings().withDefaults()
	key, err := sessionKey(opts.ClientSecret)
	if err != nil {
		return err
	}

	now := time.Now().Truncate(time.Second)
	expiresAt := now.Add(opts.SessionTTL)

	value, err := signSession(key, subject, now, expiresAt)
	if err != nil {
		return err
	}

	http.SetCookie(w, newCookie(SessionCookieName, value, 0, expiresAt, opts.CookieSecure))

	return nil
}

func (s *sessionManager) authenticate(w http.ResponseWriter, r *http.Request) (*User, error) {
	opts := s.settings().withDefaults()

	cookie, err := r.Cookie(SessionCookieName)
	if err != nil || cookie.Value == "" {
		return nil, ErrUnauthenticated
	}

	key, err := sessionKey(opts.ClientSecret)
	if err != nil {
		return nil, ErrUnauthenticated
	}

	var claims jwt.RegisteredClaims
	token, err := jwt.ParseWithClaims(cookie.Value, &claims, func(*jwt.Token) (any, error) {
		return key, nil
	},
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithExpirationRequired(),
		jwt.WithIssuedAt(),
	)
	if err != nil || !token.Valid || claims.Subject == "" {
		return nil, ErrUnauthenticated
	}

	if time.Until(claims.ExpiresAt.Time) < opts.SessionTTL/2 {
		if err := s.start(w, claims.Subject); err != nil {
			slog.Warn("Failed to renew session", "error", err)
		}
	}

	return &User{Subject: claims.Subject}, nil
}

func (s *sessionManager) clear(w http.ResponseWriter) {
	opts := s.settings().withDefaults()
	http.SetCookie(w, newCookie(SessionCookieName, "", -1, time.Time{}, opts.CookieSecure))
}

func sessionKey(secret string) ([]byte, error) {
	if secret == "" {
		return nil, ErrMissingOIDCFields
	}

	return hkdf.Key(sha256.New, []byte(secret), nil, sessionKeyInfo, sessionKeySize)
}

func signSession(key []byte, subject string, issuedAt, expiresAt time.Time) (string, error) {
	claims := jwt.RegisteredClaims{
		Subject:   subject,
		IssuedAt:  jwt.NewNumericDate(issuedAt),
		ExpiresAt: jwt.NewNumericDate(expiresAt),
	}

	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(key)
}
