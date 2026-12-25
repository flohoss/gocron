package handlers

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humaecho"
	"github.com/flohoss/gocron/internal/auth"
	"github.com/labstack/echo/v5"
)

const sessionScheme = "cookieAuth"

func requireSession(api huma.API, authService *auth.Auth) func(huma.Context, func(huma.Context)) {
	return func(ctx huma.Context, next func(huma.Context)) {
		if !authService.Enabled() {
			next(ctx)
			return
		}

		if _, err := authService.Authenticate(humaecho.Unwrap(ctx)); err != nil {
			_ = huma.WriteErr(api, ctx, http.StatusUnauthorized, "Authentication required")
			return
		}

		next(ctx)
	}
}

type AuthHandler struct {
	Auth *auth.Auth
}

func NewAuthHandler(authService *auth.Auth) *AuthHandler {
	return &AuthHandler{Auth: authService}
}

func (ah *AuthHandler) Register(api huma.API) {
	group := huma.NewGroup(api)
	group.UseMiddleware(injectEchoContext)
	huma.Register(group, logoutOperation(), ah.logoutHandler)
	huma.Register(group, meOperation(), ah.meHandler)
}

func logoutOperation() huma.Operation {
	return huma.Operation{
		OperationID: "post-auth-logout",
		Method:      http.MethodPost,
		Path:        auth.LogoutRoute,
		Summary:     "Logout",
		Description: "Clears the session cookie.",
		Tags:        []string{"Auth"},
		Security:    []map[string][]string{{sessionScheme: {}}},
	}
}

func meOperation() huma.Operation {
	return huma.Operation{
		OperationID: "get-auth-me",
		Method:      http.MethodGet,
		Path:        auth.MeRoute,
		Summary:     "Get current user",
		Description: "Returns whether single sign-on is enabled and the identity of the current session.",
		Tags:        []string{"Auth"},
		Security:    []map[string][]string{{sessionScheme: {}}},
	}
}

type currentUserBody struct {
	Authenticated bool `json:"authenticated"`
	AuthEnabled   bool `json:"auth_enabled" doc:"Whether single sign-on is enabled on this instance."`
}

type logoutBody struct {
	Redirect string `json:"redirect" doc:"Where the SPA should navigate after the session was cleared. Always '/'; provider-side logout is out of scope."`
}

type logoutResponse struct {
	Body logoutBody
}

type currentUserResponse struct {
	Body currentUserBody
}

func (ah *AuthHandler) loginHandler(c *echo.Context) error {
	if !ah.Auth.Enabled() {
		return echo.NewHTTPError(http.StatusNotFound, "Not found")
	}

	if err := ah.Auth.StartLogin(c, c.QueryParam("redirect")); err != nil {
		slog.Error("Failed to start login", "error", err)

		return c.Redirect(http.StatusFound, auth.LoginPageURL(auth.ClassifyLoginError(err)))
	}

	return nil
}

func (ah *AuthHandler) callbackHandler(c *echo.Context) error {
	if !ah.Auth.Enabled() {
		return echo.NewHTTPError(http.StatusNotFound, "Not found")
	}

	result, failure := ah.Auth.HandleCallback(c)
	if failure != nil {
		auth.LogFailure(failure)

		return c.Redirect(http.StatusFound, auth.LoginPageURL(failure.Code))
	}

	slog.Info("User logged in", "subject", result.Subject)

	return c.Redirect(http.StatusFound, result.Redirect)
}

func (ah *AuthHandler) logoutHandler(ctx context.Context, _ *struct{}) (*logoutResponse, error) {
	ah.Auth.ClearSession(echoContextFrom(ctx))

	return &logoutResponse{Body: logoutBody{Redirect: "/"}}, nil
}

func (ah *AuthHandler) meHandler(ctx context.Context, _ *struct{}) (*currentUserResponse, error) {
	if !ah.Auth.Enabled() {
		return &currentUserResponse{Body: currentUserBody{AuthEnabled: false}}, nil
	}

	if _, err := ah.Auth.Authenticate(echoContextFrom(ctx)); err != nil {
		return &currentUserResponse{Body: currentUserBody{AuthEnabled: true}}, nil
	}

	return &currentUserResponse{Body: currentUserBody{Authenticated: true, AuthEnabled: true}}, nil
}
