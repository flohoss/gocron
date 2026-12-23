package handlers

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/danielgtaylor/huma/v2"

	"github.com/flohoss/gocron/internal/jobs"
)

type failingListJobsService struct {
	stubJobService
}

func (s *failingListJobsService) ListJobs() ([]jobs.JobView, error) {
	return nil, errors.New("database is locked (5) (SQLITE_BUSY)")
}

func TestListJobsHandler_ReturnsServiceUnavailableOnQueryError(t *testing.T) {
	// A transient read failure must reach the client instead of an empty 200,
	// otherwise the SPA treats it as "no jobs" and blanks the home page.
	h := NewJobHandler(&failingListJobsService{})

	_, err := h.listJobsHandler(context.Background(), &struct{}{})
	if err == nil {
		t.Fatal("expected an error when listing jobs fails")
	}

	statusErr, ok := err.(huma.StatusError)
	if !ok {
		t.Fatalf("expected a huma status error, got %T", err)
	}
	if statusErr.GetStatus() != http.StatusServiceUnavailable {
		t.Fatalf("expected status %d, got %d", http.StatusServiceUnavailable, statusErr.GetStatus())
	}
}
