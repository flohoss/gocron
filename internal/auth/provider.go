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
	mu        sync.Mutex
	state     *providerState
	issuerURL string
	clientID  string
	secret    string
}

type providerState struct {
	verifier *oidc.IDTokenVerifier
	config   oauth2.Config
}

func randomToken() string {
	return rand.Text()
}

func newProvider(opts Options) *provider {
	return &provider{
		issuerURL: opts.IssuerURL,
		clientID:  opts.ClientID,
		secret:    opts.ClientSecret,
	}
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
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.state != nil {
		return p.state, nil
	}

	state, err := p.discover()
	if err != nil {
		return nil, err
	}
	p.state = state

	return state, nil
}

func (p *provider) discover() (*providerState, error) {
	ctx, cancel := context.WithTimeout(context.Background(), discoveryTimeout)
	defer cancel()

	oidcProvider, err := oidc.NewProvider(ctx, p.issuerURL)
	if err != nil {
		slog.Warn("OIDC discovery failed, will retry on the next request", "issuer", p.issuerURL, "error", err)

		return nil, fmt.Errorf("%w: discovery for %q failed: %w", ErrProviderUnavailable, p.issuerURL, err)
	}

	slog.Info("SSO provider discovered", "issuer", p.issuerURL)

	return &providerState{
		verifier: oidcProvider.Verifier(&oidc.Config{
			ClientID: p.clientID,
		}),
		config: oauth2.Config{
			ClientID: p.clientID,
			Endpoint: oidcProvider.Endpoint(),
			Scopes:   []string{"openid"},
		},
	}, nil
}

func (p *provider) oauthConfig(redirectURL string) (oauth2.Config, *oidc.IDTokenVerifier, error) {
	state, err := p.resolve()
	if err != nil {
		return oauth2.Config{}, nil, err
	}

	login := state.config
	login.ClientSecret = p.secret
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
