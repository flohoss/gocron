package auth

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

const discoveryTimeout = 10 * time.Second

type provider struct {
	mu       sync.Mutex
	state    *providerState
	settings func() Options
}

type providerState struct {
	key      string
	verifier *oidc.IDTokenVerifier
	config   oauth2.Config
}

func randomToken() string {
	return rand.Text()
}

func newProvider(settings func() Options) *provider {
	return &provider{settings: settings}
}

func (p *provider) warm() {
	go func() {
		_, _ = p.resolve()
	}()
}

func (p *provider) isResolved() bool {
	p.mu.Lock()
	defer p.mu.Unlock()

	return p.state != nil
}

func (p *provider) resolve() (*providerState, error) {
	opts := p.settings().withDefaults()
	key := opts.IssuerURL + "|" + opts.ClientID

	p.mu.Lock()
	defer p.mu.Unlock()

	if p.state != nil && p.state.key == key {
		return p.state, nil
	}

	state, err := discover(opts, key)
	if err != nil {
		return nil, err
	}
	p.state = state

	return state, nil
}

func discover(opts Options, key string) (*providerState, error) {
	ctx, cancel := context.WithTimeout(context.Background(), discoveryTimeout)
	defer cancel()

	oidcProvider, err := oidc.NewProvider(ctx, opts.IssuerURL)
	if err != nil {
		slog.Warn("OIDC discovery failed, will retry on the next request", "issuer", opts.IssuerURL, "error", err)

		return nil, fmt.Errorf("%w: discovery for %q failed: %w", ErrProviderUnavailable, opts.IssuerURL, err)
	}

	slog.Info("SSO provider discovered", "issuer", opts.IssuerURL)

	return &providerState{
		key: key,
		verifier: oidcProvider.Verifier(&oidc.Config{
			ClientID: opts.ClientID,
		}),
		config: oauth2.Config{
			ClientID: opts.ClientID,
			Endpoint: oidcProvider.Endpoint(),
			Scopes:   []string{"openid"},
		},
	}, nil
}

func (p *provider) oauthConfig(redirectURL string) (oauth2.Config, *oidc.IDTokenVerifier, error) {
	opts := p.settings().withDefaults()

	state, err := p.resolve()
	if err != nil {
		return oauth2.Config{}, nil, err
	}

	login := state.config
	login.ClientSecret = opts.ClientSecret
	login.RedirectURL = redirectURL

	return login, state.verifier, nil
}

func (p *provider) exchange(ctx context.Context, code, verifier, redirectURL string) (string, error) {
	login, idTokenVerifier, err := p.oauthConfig(redirectURL)
	if err != nil {
		return "", err
	}

	token, err := login.Exchange(ctx, code, oauth2.VerifierOption(verifier))
	if err != nil {
		return "", fmt.Errorf("failed to exchange authorization code: %w", err)
	}

	rawIDToken, ok := token.Extra("id_token").(string)
	if !ok || rawIDToken == "" {
		return "", errors.New("OIDC provider did not return an id_token")
	}

	idToken, err := idTokenVerifier.Verify(ctx, rawIDToken)
	if err != nil {
		return "", fmt.Errorf("failed to verify id_token: %w", err)
	}

	if idToken.Subject == "" {
		return "", errors.New("OIDC provider returned an id_token without a subject")
	}

	return idToken.Subject, nil
}
