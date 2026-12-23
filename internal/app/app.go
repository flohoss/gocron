package app

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/labstack/echo/v5"

	"github.com/flohoss/gocron/config"
	"github.com/flohoss/gocron/handlers"
	"github.com/flohoss/gocron/internal/auth"
	"github.com/flohoss/gocron/internal/events"
	"github.com/flohoss/gocron/internal/jobs"
	"github.com/flohoss/gocron/internal/software"
)

func Run(ctx context.Context, configFile string) error {
	cfg, err := config.New(configFile)
	if err != nil {
		return err
	}

	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{
		Level: cfg.LogLevelVar(),
	}))
	slog.SetDefault(logger)

	software.Install(cfg)

	var jobService *jobs.JobService
	ev := events.New(func(streamID string) {
		if streamID == events.EventStatus {
			jobService.Events.SendJobEvent(jobService.CanStartRun(), nil, nil)
		}
	})
	jobService, err = jobs.NewJobService(cfg, ev)
	if err != nil {
		return err
	}

	authService, err := auth.New(func() auth.Options {
		oidc := cfg.Auth().OIDC
		return auth.Options{
			Enabled:      oidc.Enabled,
			IssuerURL:    oidc.IssuerURL,
			ClientID:     oidc.ClientID,
			ClientSecret: oidc.ClientSecret,
			SessionTTL:   oidc.SessionTTL,
			CookieSecure: oidc.CookieSecure,
			AppURL:       cfg.AppURL(),
		}
	})
	if err != nil {
		return err
	}

	jh := handlers.NewJobHandler(jobService)
	cs := jobs.NewCommandService(cfg, jobService.Events)
	ch := handlers.NewCommandHandler(cs)
	ah := handlers.NewAuthHandler(authService)
	e := handlers.InitRouter(cfg)
	handlers.SetupRouter(e, authService, jh, ch, ah)

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	shutdownDone := make(chan struct{})
	go func() {
		<-runCtx.Done()
		slog.Info("Shutting down scheduler and running jobs")
		jobService.Shutdown()
		close(shutdownDone)
	}()

	slog.Info("Starting server", "url", fmt.Sprintf("http://%s", cfg.Server()))
	sc := echo.StartConfig{
		Address:         cfg.Server(),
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
	startErr := sc.Start(runCtx, e)
	cancel()
	<-shutdownDone
	jobService.Close()

	return startErr
}
