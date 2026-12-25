package handlers

import (
	"net/http"

	"github.com/flohoss/gocron/internal/jobs"
	"github.com/labstack/echo/v5"
)

type stubJobService struct{}

func (s *stubJobService) GetHandler() echo.HandlerFunc {
	return func(c *echo.Context) error {
		return c.NoContent(http.StatusOK)
	}
}

func (s *stubJobService) ListJobs() ([]jobs.JobView, error) { return nil, nil }

func (s *stubJobService) ListRuns(string, int64) ([]jobs.RunView, error) { return nil, nil }

func (s *stubJobService) RunAllJobs() (bool, error) { return true, nil }

func (s *stubJobService) StartJob(string) error { return nil }

func (s *stubJobService) ChangeJob(jobs.Action, string) error { return nil }

type stubCommandsService struct{}

func (s *stubCommandsService) ExecuteCommand(string, string) error { return nil }
