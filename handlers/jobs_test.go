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

type bucketChangeJobService struct {
	stubJobService
	lastAction jobs.Action
	lastName   string
	err        error
}

func (s *bucketChangeJobService) ChangeJob(action jobs.Action, name string) error {
	s.lastAction = action
	s.lastName = name
	return s.err
}

func TestChangeJobHandler_ForwardsBucketToggle(t *testing.T) {
	service := &bucketChangeJobService{}
	h := NewJobHandler(service)

	if _, err := h.changeJobHandler(context.Background(), &struct {
		Name   string      `query:"name" maxLength:"255" doc:"job or bucket name"`
		Action jobs.Action `query:"action" enum:"toggle,toggle_bucket,disable_all,enable_all,enable_scheduled,enable_non_scheduled" doc:"action to perform"`
	}{
		Name:   "Nightly Backups",
		Action: jobs.ToggleBucket,
	}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if service.lastAction != jobs.ToggleBucket || service.lastName != "Nightly Backups" {
		t.Fatalf("unexpected forwarding: action=%q name=%q", service.lastAction, service.lastName)
	}
}

func TestChangeJobHandler_ReturnsNotFoundForUnknownBucket(t *testing.T) {
	service := &bucketChangeJobService{err: jobs.ErrBucketNotFound}
	h := NewJobHandler(service)

	_, err := h.changeJobHandler(context.Background(), &struct {
		Name   string      `query:"name" maxLength:"255" doc:"job or bucket name"`
		Action jobs.Action `query:"action" enum:"toggle,toggle_bucket,disable_all,enable_all,enable_scheduled,enable_non_scheduled" doc:"action to perform"`
	}{
		Name:   "Missing",
		Action: jobs.ToggleBucket,
	})
	if err == nil {
		t.Fatal("expected an error for an unknown bucket")
	}
	statusErr, ok := err.(huma.StatusError)
	if !ok || statusErr.GetStatus() != http.StatusNotFound {
		t.Fatalf("expected 404 status error, got %T %v", err, err)
	}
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
