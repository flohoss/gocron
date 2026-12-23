package handlers

import (
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humaecho"
	"github.com/flohoss/gocron/config"
	"github.com/flohoss/gocron/internal/auth"
	"github.com/flohoss/gocron/internal/buildinfo"
	"github.com/labstack/echo/v5"
	"github.com/labstack/echo/v5/middleware"
)

func longCacheLifetime(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c *echo.Context) error {
		c.Response().Header().Set(echo.HeaderCacheControl, "public, max-age=31536000")
		return next(c)
	}
}

func healthHandler(c *echo.Context) error {
	return c.String(http.StatusOK, ".")
}

func InitRouter(cfg *config.Store) *echo.Echo {
	e := echo.NewWithConfig(echo.Config{
		Logger:      slog.Default(),
		IPExtractor: dynamicIPExtractor(cfg),
		// Group middleware must stay scoped to the routes registered through
		// the group. Without this flag Echo auto-registers 404 catch-alls for
		// every group with middleware, which would run the session check on
		// every unmatched request including the SPA shell.
		NoGroupAutoRegister404Routes: true,
	})

	e.Use(middleware.Recover())
	e.Use(echoContextMiddleware)
	e.Use(buildCORSMiddleware(cfg))
	e.Use(buildRateLimitMiddleware(cfg))
	e.Use(buildRequestLoggerMiddleware(cfg))
	e.Use(middleware.GzipWithConfig(middleware.GzipConfig{
		Skipper: func(c *echo.Context) bool {
			return strings.Contains(c.Path(), "events")
		},
	}))

	e.Renderer = initTemplates()

	return e
}

func buildRequestLoggerMiddleware(cfg *config.Store) echo.MiddlewareFunc {
	requestLogger := middleware.RequestLogger()

	return func(next echo.HandlerFunc) echo.HandlerFunc {
		withLogger := requestLogger(next)
		return func(c *echo.Context) error {
			if cfg.LogLevel() != slog.LevelDebug {
				return next(c)
			}

			return withLogger(c)
		}
	}
}

func buildIPExtractor(trustedProxies []string) echo.IPExtractor {
	if len(trustedProxies) == 0 {
		return echo.ExtractIPDirect()
	}

	options := []echo.TrustOption{
		echo.TrustLoopback(false),
		echo.TrustLinkLocal(false),
		echo.TrustPrivateNet(false),
	}
	for _, proxy := range trustedProxies {
		_, network, err := net.ParseCIDR(proxy)
		if err != nil {
			slog.Error("Ignoring invalid trusted proxy entry", "entry", proxy, "error", err)
			continue
		}
		options = append(options, echo.TrustIPRange(network))
	}

	return echo.ExtractIPFromXFFHeader(options...)
}

func dynamicIPExtractor(cfg *config.Store) echo.IPExtractor {
	var (
		mu        sync.Mutex
		key       string
		extractor echo.IPExtractor
	)

	return func(r *http.Request) string {
		proxies := cfg.TrustedProxies()
		proxyKey := strings.Join(proxies, ",")

		mu.Lock()
		if extractor == nil || proxyKey != key {
			key = proxyKey
			extractor = buildIPExtractor(proxies)
		}
		current := extractor
		mu.Unlock()

		return current(r)
	}
}

func buildCORSMiddleware(cfg *config.Store) echo.MiddlewareFunc {
	return middleware.CORSWithConfig(middleware.CORSConfig{
		UnsafeAllowOriginFunc: func(c *echo.Context, origin string) (string, bool, error) {
			allowed := cfg.CORS().AllowOrigins
			if slices.Contains(allowed, "*") {
				return "*", true, nil
			}
			if slices.Contains(allowed, origin) {
				return origin, true, nil
			}
			return "", false, nil
		},
	})
}

func buildRateLimitMiddleware(cfg *config.Store) echo.MiddlewareFunc {
	limiter := middleware.RateLimiterWithConfig(middleware.RateLimiterConfig{
		Store: &dynamicRateLimiter{cfg: cfg},
	})

	return func(next echo.HandlerFunc) echo.HandlerFunc {
		limited := limiter(next)
		return func(c *echo.Context) error {
			if !cfg.RateLimit().Enabled {
				return next(c)
			}

			return limited(c)
		}
	}
}

type dynamicRateLimiter struct {
	cfg      *config.Store
	mu       sync.Mutex
	settings config.RateLimitSettings
	store    *middleware.RateLimiterMemoryStore
}

func (d *dynamicRateLimiter) current() *middleware.RateLimiterMemoryStore {
	settings := d.cfg.RateLimit()

	d.mu.Lock()
	defer d.mu.Unlock()

	if d.store == nil || d.settings != settings {
		d.settings = settings
		d.store = middleware.NewRateLimiterMemoryStoreWithConfig(middleware.RateLimiterMemoryStoreConfig{
			Rate:  settings.Rate,
			Burst: settings.Burst,
		})
	}

	return d.store
}

func (d *dynamicRateLimiter) Allow(identifier string) (bool, error) {
	return d.current().Allow(identifier)
}

func (d *dynamicRateLimiter) AllowContext(c *echo.Context, identifier string) (bool, error) {
	return d.current().AllowContext(c, identifier)
}

func SetupRouter(e *echo.Echo, authService *auth.Auth, jh *JobHandler, ch *CommandHandler, ah *AuthHandler) {
	e.GET("/health", healthHandler)
	e.HEAD("/health", healthHandler)

	h := huma.DefaultConfig("GoCron API", buildinfo.Version)
	h.OpenAPIPath = "/api/openapi"
	h.DocsPath = "/api/docs"
	h.SchemasPath = "/api/schemas"
	h.Servers = []*huma.Server{{URL: ""}}
	h.Components.SecuritySchemes = map[string]*huma.SecurityScheme{
		sessionScheme: {
			Type:        "apiKey",
			Name:        auth.SessionCookieName,
			In:          "cookie",
			Description: "Session cookie issued by " + auth.CallbackRoute + ".",
		},
	}

	// Only the routes registered on this API carry the session check. Echo
	// applies group middleware by route, so the public spec, docs, schemas, SPA
	// shell, assets and the auth lifecycle stay open without any skipper.
	api := humaecho.NewWithGroup(e, e.Group("", authService.Middleware()), h)

	e.GET("/api/events", authService.Middleware()(jh.JobService.GetHandler()))
	huma.Register(api, ch.executeCommandOperation(), ch.executeCommandHandler)
	huma.Register(api, jh.listJobsOperation(), jh.listJobsHandler)
	huma.Register(api, jh.listRunsOperation(), jh.listRunsHandler)
	huma.Register(api, jh.executeJobsOperation(), jh.executeJobsHandler)
	huma.Register(api, jh.executeJobOperation(), jh.executeJobHandler)
	huma.Register(api, jh.changeJobOperation(), jh.changeJobHandler)

	ah.Register(humaecho.New(e, h))
	e.GET(auth.LoginRoute, ah.loginHandler)
	e.GET(auth.CallbackRoute, ah.callbackHandler)

	e.GET(auth.LoginPagePath, func(c *echo.Context) error {
		return c.Render(http.StatusOK, "index.html", nil)
	})

	e.GET("/robots.txt", func(ctx *echo.Context) error {
		return ctx.String(http.StatusOK, "User-agent: *\nDisallow: /")
	})

	registerStaticRoutes(e)
	registerFallbackRoutes(e, authService)
}

func registerFallbackRoutes(e *echo.Echo, authService *auth.Auth) {
	e.RouteNotFound("/api/*", func(ctx *echo.Context) error {
		return echo.NewHTTPError(http.StatusNotFound, "Not found")
	})

	e.RouteNotFound("/*", func(ctx *echo.Context) error {
		if ctx.Request().Method != http.MethodGet {
			return echo.NewHTTPError(http.StatusNotFound, "Not found")
		}

		if authService.Enabled() {
			if _, err := authService.Authenticate(ctx); err != nil {
				return ctx.Redirect(http.StatusFound, auth.LoginPagePath)
			}
		}

		return ctx.Render(http.StatusOK, "index.html", nil)
	})
}
