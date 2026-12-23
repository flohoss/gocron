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
	cookie string
	secure bool
	ttl    time.Duration
	key    []byte
}

func newSessionManager(opts Options) (*sessionManager, error) {
	manager := &sessionManager{
		cookie: SessionCookieName,
		secure: opts.CookieSecure,
		ttl:    opts.SessionTTL,
	}
	if opts.ClientSecret == "" {
		return manager, nil
	}

	key, err := hkdf.Key(sha256.New, []byte(opts.ClientSecret), nil, sessionKeyInfo, sessionKeySize)
	if err != nil {
		return nil, err
	}
	manager.key = key

	return manager, nil
}

func (s *sessionManager) start(w http.ResponseWriter, subject string) error {
	if len(s.key) == 0 {
		return ErrMissingOIDCFields
	}

	now := time.Now().Truncate(time.Second)
	expiresAt := now.Add(s.ttl)

	value, err := s.sign(subject, now, expiresAt)
	if err != nil {
		return err
	}

	http.SetCookie(w, newCookie(s.cookie, value, 0, expiresAt, s.secure))

	return nil
}

func (s *sessionManager) authenticate(w http.ResponseWriter, r *http.Request) (*User, error) {
	cookie, err := r.Cookie(s.cookie)
	if err != nil || cookie.Value == "" || len(s.key) == 0 {
		return nil, ErrUnauthenticated
	}

	var claims jwt.RegisteredClaims
	token, err := jwt.ParseWithClaims(cookie.Value, &claims, func(*jwt.Token) (any, error) {
		return s.key, nil
	},
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithExpirationRequired(),
		jwt.WithIssuedAt(),
	)
	if err != nil || !token.Valid || claims.Subject == "" {
		return nil, ErrUnauthenticated
	}

	if s.needsRenewal(claims.ExpiresAt.Time) {
		if err := s.start(w, claims.Subject); err != nil {
			slog.Warn("Failed to renew session", "error", err)
		}
	}

	return &User{Subject: claims.Subject}, nil
}

func (s *sessionManager) needsRenewal(expiresAt time.Time) bool {
	return time.Until(expiresAt) < s.ttl/2
}

func (s *sessionManager) clear(w http.ResponseWriter) {
	http.SetCookie(w, newCookie(s.cookie, "", -1, time.Time{}, s.secure))
}

func (s *sessionManager) sign(subject string, issuedAt, expiresAt time.Time) (string, error) {
	claims := jwt.RegisteredClaims{
		Subject:   subject,
		IssuedAt:  jwt.NewNumericDate(issuedAt),
		ExpiresAt: jwt.NewNumericDate(expiresAt),
	}

	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(s.key)
}
