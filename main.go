package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/labstack/echo/v5"

	"github.com/flohoss/gocron/config"
	"github.com/flohoss/gocron/handlers"
	"github.com/flohoss/gocron/internal/buildinfo"
	"github.com/flohoss/gocron/internal/cli"
	"github.com/flohoss/gocron/internal/events"
	"github.com/flohoss/gocron/internal/software"
	"github.com/flohoss/gocron/services"
	"github.com/flohoss/gosso/v3"
)

func main() {
	opts, err := cli.Parse(os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, err.Error())
		os.Exit(2)
	}

	if opts.ShowVersion {
		fmt.Println(buildinfo.Summary())
		return
	}

	config.New(opts.ConfigFile)

	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{
		Level: config.LogLevelVar(),
	}))
	slog.SetDefault(logger)

	software.Install()

	js, err := services.NewJobService()
	if err != nil {
		slog.Error(err.Error())
		os.Exit(1)
	}

	authService, err := gosso.New(gosso.Options{
		Enabled:      config.GetAuth().OIDC.Enabled,
		IssuerURL:    config.GetAuth().OIDC.IssuerURL,
		ClientID:     config.GetAuth().OIDC.ClientID,
		ClientSecret: config.GetAuth().OIDC.ClientSecret,
		SessionTTL:   config.GetAuth().OIDC.SessionTTL,
		CookieSecure: config.GetAuth().OIDC.CookieSecure,
		CookieName:   "gocron_session",
		AppURL:       config.GetAppUrl(),
		DB:           js.GetDB(),
	})
	if err != nil {
		slog.Error(err.Error())
		os.Exit(1)
	}

	js.SetEvents(events.New(func(streamID string) {
		if streamID == events.EventStatus {
			js.Events.SendJobEvent(js.CanStartRun(), nil, nil)
		}
	}))
	jh := handlers.NewJobHandler(js)

	cs := services.NewCommandService(js.Events)
	ch := handlers.NewCommandHandler(cs)
	e := handlers.InitRouter()
	handlers.SetupRouter(e, authService, jh, ch)

	slog.Info("Starting server", "url", fmt.Sprintf("http://%s", config.GetServer()))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	shutdownDone := make(chan struct{})
	go func() {
		<-ctx.Done()
		slog.Info("Shutting down scheduler and running jobs")
		js.Shutdown()
		close(shutdownDone)
	}()

	go authService.Cleanup(ctx)

	sc := echo.StartConfig{
		Address:         config.GetServer(),
		HideBanner:      true,
		HidePort:        true,
		GracefulTimeout: 10 * time.Second,
		BeforeServeFunc: func(s *http.Server) error {
			s.ReadHeaderTimeout = 10 * time.Second
			s.ReadTimeout = 30 * time.Second
			s.IdleTimeout = 120 * time.Second
			return nil
		},
	}
	if err := sc.Start(ctx, e); err != nil {
		slog.Error("Failed to start server", "error", err)
	}
	stop()
	<-shutdownDone

	js.Close()
}
