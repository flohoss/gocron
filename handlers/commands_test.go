package handlers

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/humatest"
	"github.com/flohoss/gocron/config"
	"github.com/flohoss/gocron/internal/jobs"
	"github.com/spf13/viper"
)

type mockCommandsService struct {
	lastCmd, lastJobSlug string
	called               chan struct{}
	cfg                  *config.Store
}

func (m *mockCommandsService) ExecuteCommand(cmdString, jobSlug string) error {
	if jobSlug != "" && m.cfg != nil && m.cfg.JobByName(jobSlug) == nil {
		return jobs.ErrJobNotFound
	}
	m.lastCmd, m.lastJobSlug = cmdString, jobSlug
	select {
	case m.called <- struct{}{}:
	default:
	}
	return nil
}

func loadCommandTestConfig(t *testing.T, store *config.Store) {
	t.Helper()

	v := viper.New()
	v.Set("time_zone", "UTC")
	v.Set("server.address", "127.0.0.1")
	v.Set("server.port", 8156)
	v.Set("jobs", []map[string]any{{
		"name":     "Slug Forward Test Job",
		"commands": []string{"echo test"},
	}})
	if err := store.Load(v); err != nil {
		t.Fatalf("failed to load test config: %v", err)
	}
}

func TestNewCommandHandler_AssignsService(t *testing.T) {
	mock := &mockCommandsService{}
	h := NewCommandHandler(mock)

	if h.CommandsService != mock {
		t.Fatal("expected command service to be assigned")
	}
}

func TestExecuteCommandOperation_HasExpectedMetadata(t *testing.T) {
	h := &CommandHandler{}
	op := h.executeCommandOperation()

	if op.OperationID != "post-command" {
		t.Fatalf("unexpected operation id: %q", op.OperationID)
	}
	if op.Method != http.MethodPost {
		t.Fatalf("unexpected method: %q", op.Method)
	}
	if op.Path != "/api/command" {
		t.Fatalf("unexpected path: %q", op.Path)
	}
}

func commandTestAPI(t *testing.T, mock *mockCommandsService) humatest.TestAPI {
	t.Helper()
	_, api := humatest.New(t)
	h := &CommandHandler{CommandsService: mock}
	huma.Register(api, h.executeCommandOperation(), h.executeCommandHandler)
	return api
}

func postCommand(api humatest.TestAPI, command string, jobSlug string) *httptest.ResponseRecorder {
	fields := []([2]string){{"command", command}}
	if jobSlug != "" {
		fields = append(fields, [2]string{"job_slug", jobSlug})
	}

	var body strings.Builder
	for _, field := range fields {
		fmt.Fprintf(&body, "--BOUNDARY\r\nContent-Disposition: form-data; name=%q\r\n\r\n%s\r\n", field[0], field[1])
	}
	body.WriteString("--BOUNDARY--\r\n")

	return api.Post("/api/command",
		"Content-Type: multipart/form-data; boundary=BOUNDARY",
		strings.NewReader(body.String()))
}

func waitForMock(t *testing.T, mock *mockCommandsService) {
	t.Helper()
	select {
	case <-mock.called:
	case <-time.After(2 * time.Second):
		t.Fatal("expected the command service to be called")
	}
}

func TestExecuteCommandHandler_ForwardsCommandWithoutJob(t *testing.T) {
	mock := &mockCommandsService{called: make(chan struct{}, 1)}
	api := commandTestAPI(t, mock)

	rec := postCommand(api, "echo hi", "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("expected 204, got %d: %s", rec.Code, rec.Body.String())
	}
	waitForMock(t, mock)

	if mock.lastCmd != "echo hi" {
		t.Fatalf("unexpected command forwarded: %q", mock.lastCmd)
	}
	if mock.lastJobSlug != "" {
		t.Fatalf("expected empty job slug, got %q", mock.lastJobSlug)
	}
}

func TestExecuteCommandHandler_ForwardsJobSlug(t *testing.T) {
	store := config.NewStore("")
	loadCommandTestConfig(t, store)

	mock := &mockCommandsService{called: make(chan struct{}, 1), cfg: store}
	api := commandTestAPI(t, mock)

	rec := postCommand(api, "echo hi", "slug-forward-test-job")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("expected 204, got %d: %s", rec.Code, rec.Body.String())
	}
	waitForMock(t, mock)

	if mock.lastCmd != "echo hi" {
		t.Fatalf("unexpected command forwarded: %q", mock.lastCmd)
	}
	if mock.lastJobSlug != "slug-forward-test-job" {
		t.Fatalf("unexpected job slug forwarded: %q", mock.lastJobSlug)
	}
}

func TestExecuteCommandHandler_RejectsUnknownJob(t *testing.T) {
	store := config.NewStore("")
	loadCommandTestConfig(t, store)

	mock := &mockCommandsService{called: make(chan struct{}, 1), cfg: store}
	api := commandTestAPI(t, mock)

	rec := postCommand(api, "echo hi", "no-such-job")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for unknown job, got %d: %s", rec.Code, rec.Body.String())
	}
	select {
	case <-mock.called:
		t.Fatal("expected the service not to be called for an unknown job")
	case <-time.After(200 * time.Millisecond):
	}
}
