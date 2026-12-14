package handlers

import (
	"net/http"

	"github.com/flohoss/gocron/config"
	"github.com/flohoss/gocron/services"
	"github.com/flohoss/gocron/services/jobs"
	"github.com/labstack/echo/v5"
)

type stubJobService struct {
	queries *jobs.Queries
}

func (s *stubJobService) GetQueries() *jobs.Queries { return s.queries }

func (s *stubJobService) GetHandler() echo.HandlerFunc {
	return func(c *echo.Context) error {
		return c.NoContent(http.StatusOK)
	}
}

func (s *stubJobService) IsIdle() bool { return true }

func (s *stubJobService) ExecuteJobs([]config.Job) (bool, error) { return true, nil }

func (s *stubJobService) ExecuteJob(*config.Job) bool { return true }

func (s *stubJobService) ListJobs() ([]services.JobView, error) { return nil, nil }

func (s *stubJobService) ListRuns(string, int64) ([]services.RunView, error) { return nil, nil }

type stubCommandsService struct{ calledWith []string }

func (s *stubCommandsService) ExecuteCommand(cmdString, jobSlug string) {
	s.calledWith = append(s.calledWith, cmdString+"\x00"+jobSlug)
}
