package handlers

import (
	"github.com/flohoss/gocron/internal/jobs"
)

type stubJobService struct{}

func (s *stubJobService) ListJobs() ([]jobs.JobView, error) { return nil, nil }

func (s *stubJobService) ListRuns(string, int64) ([]jobs.RunView, error) { return nil, nil }

func (s *stubJobService) RunAllJobs() (bool, error) { return true, nil }

func (s *stubJobService) StartJob(string) error { return nil }

func (s *stubJobService) ChangeJob(jobs.Action, string) error { return nil }

type stubCommandsService struct{}

func (s *stubCommandsService) ExecuteCommand(string, string) error { return nil }
