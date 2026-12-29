package handlers

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/humatest"

	"github.com/flohoss/gocron/config"
	"github.com/flohoss/gocron/internal/jobs"
)

type failingListJobsService struct {
	stubJobService
}

func (s *failingListJobsService) ListJobs() ([]jobs.JobView, error) {
	return nil, errors.New("database is locked (5) (SQLITE_BUSY)")
}

type recordingJobService struct {
	stubJobService
	states []config.JobState
	err    error
}

func (s *recordingJobService) ChangeJobs(states []config.JobState) error {
	s.states = append([]config.JobState(nil), states...)
	return s.err
}

type recordingRunnerService struct {
	stubJobService
	runErr      error
	startErr    error
	startedName string
}

func (s *recordingRunnerService) RunAllJobs() (bool, error) {
	return s.runErr == nil, s.runErr
}

func (s *recordingRunnerService) StartJob(name string) error {
	s.startedName = name
	return s.startErr
}

type recordingRunsService struct {
	stubJobService
	name   string
	limit  int64
	before int64
	runs   []jobs.RunView
	err    error
}

func (s *recordingRunsService) ListRuns(name string, limit, before int64) ([]jobs.RunView, error) {
	s.name = name
	s.limit = limit
	s.before = before
	return s.runs, s.err
}

func listRunsTestAPI(t *testing.T, service JobService) humatest.TestAPI {
	t.Helper()
	_, api := humatest.New(t)
	h := NewJobHandler(service)
	huma.Register(api, h.listRunsOperation(), h.listRunsHandler)
	return api
}

func changeJobsTestAPI(t *testing.T, service JobService) humatest.TestAPI {
	t.Helper()
	_, api := humatest.New(t)
	h := NewJobHandler(service)
	huma.Register(api, h.changeJobOperation(), h.changeJobHandler)
	return api
}

func executeJobsTestAPI(t *testing.T, service JobService) humatest.TestAPI {
	t.Helper()
	_, api := humatest.New(t)
	h := NewJobHandler(service)
	huma.Register(api, h.executeJobsOperation(), h.executeJobsHandler)
	return api
}

func executeJobTestAPI(t *testing.T, service JobService) humatest.TestAPI {
	t.Helper()
	_, api := humatest.New(t)
	h := NewJobHandler(service)
	huma.Register(api, h.executeJobOperation(), h.executeJobHandler)
	return api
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

func TestChangeJobHandler_SetsJobStatesFromBody(t *testing.T) {
	// Names with spaces and symbols must round-trip through the JSON body
	// instead of a query string, and a single job is still a one-item array.
	service := &recordingJobService{}
	api := changeJobsTestAPI(t, service)

	want := []config.JobState{
		{Name: "Job A & B", Disabled: true},
		{Name: "Job C/D", Disabled: false},
	}
	rec := api.Put("/api/jobs", want)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("expected 204, got %d: %s", rec.Code, rec.Body.String())
	}
	if len(service.states) != len(want) {
		t.Fatalf("unexpected states forwarded: %#v", service.states)
	}
	for i := range want {
		if service.states[i] != want[i] {
			t.Fatalf("state %d = %#v, want %#v", i, service.states[i], want[i])
		}
	}

	rec = api.Put("/api/jobs", []config.JobState{{Name: "Single Job", Disabled: false}})
	if rec.Code != http.StatusNoContent {
		t.Fatalf("expected 204 for single job, got %d: %s", rec.Code, rec.Body.String())
	}
	if len(service.states) != 1 || service.states[0] != (config.JobState{Name: "Single Job", Disabled: false}) {
		t.Fatalf("unexpected states forwarded: %#v", service.states)
	}
}

func TestChangeJobHandler_RejectsInvalidBodies(t *testing.T) {
	api := changeJobsTestAPI(t, &recordingJobService{})

	cases := []struct {
		name   string
		args   []any
		status int
	}{
		{name: "missing body", status: http.StatusBadRequest},
		{name: "empty body", args: []any{[]config.JobState{}}, status: http.StatusUnprocessableEntity},
		{name: "blank name", args: []any{[]config.JobState{{Name: "", Disabled: true}}}, status: http.StatusUnprocessableEntity},
		{name: "duplicate jobs", args: []any{[]config.JobState{{Name: "Job A", Disabled: true}, {Name: "Job A", Disabled: true}}}, status: http.StatusUnprocessableEntity},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := api.Put("/api/jobs", tc.args...)
			if rec.Code != tc.status {
				t.Fatalf("expected %d, got %d: %s", tc.status, rec.Code, rec.Body.String())
			}
		})
	}
}

func TestChangeJobHandler_ReturnsNotFoundForMissingJob(t *testing.T) {
	service := &recordingJobService{err: jobs.ErrJobNotFound}
	api := changeJobsTestAPI(t, service)

	rec := api.Put("/api/jobs", []config.JobState{{Name: "Missing Job", Disabled: true}})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestListRunsHandler_ForwardsCursorAndLimit(t *testing.T) {
	service := &recordingRunsService{runs: []jobs.RunView{{ID: 1}}}
	api := listRunsTestAPI(t, service)

	rec := api.Get("/api/runs/nightly-job?limit=3&before=1700000000000")
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if service.name != "nightly-job" || service.limit != 3 || service.before != 1700000000000 {
		t.Fatalf("unexpected arguments: name=%q limit=%d before=%d", service.name, service.limit, service.before)
	}

	rec = api.Get("/api/runs/nightly-job")
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for defaults, got %d: %s", rec.Code, rec.Body.String())
	}
	if service.limit != 5 || service.before != 0 {
		t.Fatalf("expected default limit 5 and before 0, got limit=%d before=%d", service.limit, service.before)
	}
}

func TestListRunsHandler_RejectsMalformedCursor(t *testing.T) {
	api := listRunsTestAPI(t, &recordingRunsService{})

	rec := api.Get("/api/runs/nightly-job?before=not-a-number")
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 for malformed cursor, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestListRunsHandler_MapsServiceErrors(t *testing.T) {
	cases := []struct {
		name   string
		err    error
		status int
	}{
		{name: "not found", err: jobs.ErrJobNotFound, status: http.StatusNotFound},
		{name: "internal error", err: errors.New("boom"), status: http.StatusInternalServerError},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			api := listRunsTestAPI(t, &recordingRunsService{err: tc.err})

			rec := api.Get("/api/runs/nightly-job")
			if rec.Code != tc.status {
				t.Fatalf("expected %d, got %d: %s", tc.status, rec.Code, rec.Body.String())
			}
		})
	}
}

func TestExecuteJobsHandler_StartsAllJobs(t *testing.T) {
	api := executeJobsTestAPI(t, &recordingRunnerService{})

	rec := api.Post("/api/jobs")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("expected 204, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestExecuteJobsHandler_ReturnsConflictWhenRunActive(t *testing.T) {
	api := executeJobsTestAPI(t, &recordingRunnerService{runErr: jobs.ErrRunActive})

	rec := api.Post("/api/jobs")
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestExecuteJobHandler_StartsRequestedJob(t *testing.T) {
	service := &recordingRunnerService{}
	api := executeJobTestAPI(t, service)

	rec := api.Post("/api/jobs/nightly-job")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("expected 204, got %d: %s", rec.Code, rec.Body.String())
	}
	if service.startedName != "nightly-job" {
		t.Fatalf("unexpected job name forwarded: %q", service.startedName)
	}
}

func TestExecuteJobHandler_MapsServiceErrors(t *testing.T) {
	cases := []struct {
		name   string
		err    error
		status int
	}{
		{name: "not found", err: jobs.ErrJobNotFound, status: http.StatusNotFound},
		{name: "internal error", err: errors.New("boom"), status: http.StatusInternalServerError},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			api := executeJobTestAPI(t, &recordingRunnerService{startErr: tc.err})

			rec := api.Post("/api/jobs/nightly-job")
			if rec.Code != tc.status {
				t.Fatalf("expected %d, got %d: %s", tc.status, rec.Code, rec.Body.String())
			}
		})
	}
}
