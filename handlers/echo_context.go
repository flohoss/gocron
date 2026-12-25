package handlers

import (
	"context"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humaecho"
	"github.com/labstack/echo/v5"
)

type echoContextKey struct{}

func injectEchoContext(ctx huma.Context, next func(huma.Context)) {
	next(huma.WithValue(ctx, echoContextKey{}, humaecho.Unwrap(ctx)))
}

func echoContextFrom(ctx context.Context) *echo.Context {
	c, _ := ctx.Value(echoContextKey{}).(*echo.Context)

	return c
}
