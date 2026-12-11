package services

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/flohoss/gocron/config"
	"github.com/flohoss/gocron/internal/events"
	"github.com/spf13/viper"
)

func testTerminalSettings() config.TerminalSettings {
	settings := config.TerminalSettings{
		AllowAllCommands: false,
		AllowedCommands: map[string]config.AllowedCommands{
			"docker": {
				Args: []string{"ps", "version"},
			},
			"cat": {
				Args: []string{"/config/config.yaml"},
			},
			"echo": {},
		},
	}
	settings.Hydrate()
	return settings
}

func TestExecute_EmptyCommandRejected(t *testing.T) {
	_, err := execute("   ", testTerminalSettings())
	if err == nil {
		t.Fatal("expected error for empty command, got nil")
	}
	if err.Error() != "empty command" {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestExecute_DisallowedCommandRejected(t *testing.T) {
	_, err := execute("whoami", testTerminalSettings())
	if err == nil {
		t.Fatal("expected error for disallowed command, got nil")
	}
	if !strings.Contains(err.Error(), `command "whoami" is not allowed`) {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestExecute_DisallowedArgumentRejected(t *testing.T) {
	_, err := execute("docker images", testTerminalSettings())
	if err == nil {
		t.Fatal("expected error for disallowed argument, got nil")
	}
	if !strings.Contains(err.Error(), `argument "images" is not allowed for command "docker"`) {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestExecute_CommandWithNoArgsRejectedWhenArgsProvided(t *testing.T) {
	_, err := execute("echo hello", testTerminalSettings())
	if err == nil {
		t.Fatal("expected error for command arguments, got nil")
	}
	if !strings.Contains(err.Error(), `command "echo" does not allow any arguments`) {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestExecute_AllowAllArgsCommandAccepted(t *testing.T) {
	settings := config.TerminalSettings{
		AllowAllCommands: false,
		AllowedCommands: map[string]config.AllowedCommands{
			"echo": {AllowAllArgs: true},
		},
	}

	out, err := execute("echo hello", settings)
	if err != nil {
		t.Fatalf("expected command to succeed, got error: %v", err)
	}
	if !strings.Contains(out, "hello") {
		t.Fatalf("unexpected output: %q", out)
	}
}

func loadEnvTestJob(t *testing.T) {
	t.Helper()

	v := viper.New()
	v.Set("time_zone", "UTC")
	v.Set("server.address", "127.0.0.1")
	v.Set("server.port", 8156)
	v.Set("job_defaults.envs", []map[string]any{{"key": "SHARED_BASE", "value": "1"}})
	v.Set("jobs", []map[string]any{{
		"name":     "Env Execute Job",
		"envs":     []map[string]any{{"key": "EXECUTE_TEST_VALUE", "value": "from-env"}},
		"commands": []string{"echo test"},
	}})
	if err := config.ValidateAndLoadConfig(v); err != nil {
		t.Fatalf("failed to load test config: %v", err)
	}
}

func TestJobEnvironment_ExpandsOrderAndLeavesProcessEnv(t *testing.T) {
	loadEnvTestJob(t)
	job := config.GetJobByName("env-execute-job")
	if job == nil {
		t.Fatal("expected test job to exist")
	}

	t.Setenv("EXISTING_VAR", "original")

	env := jobEnvironment(config.GetEnvsForJob(job))

	joined := map[string]string{}
	for _, entry := range env {
		key, value, _ := strings.Cut(entry, "=")
		joined[key] = value
	}
	if got := joined["EXECUTE_TEST_VALUE"]; got != "from-env" {
		t.Fatalf("expected job env in environ, got %q", got)
	}
	if got := joined["SHARED_BASE"]; got != "1" {
		t.Fatalf("expected default env in environ, got %q", got)
	}
	if got := joined["EXISTING_VAR"]; got != "original" {
		t.Fatalf("expected process env carried over, got %q", got)
	}

	if got := os.Getenv("EXECUTE_TEST_VALUE"); got != "" {
		t.Fatalf("expected process env untouched, got %q", got)
	}
	if got := os.Getenv("EXISTING_VAR"); got != "original" {
		t.Fatalf("expected pre-existing env untouched, got %q", got)
	}
}

func TestExecuteCommand_UsesJobEnvironmentWithoutTouchingProcess(t *testing.T) {
	loadEnvTestJob(t)

	t.Setenv("EXECUTE_TEST_VALUE", "process-value")

	events := events.New(nil)
	cs := NewCommandService(events)

	done := make(chan struct{})
	go func() {
		cs.ExecuteCommand("echo value=[$EXECUTE_TEST_VALUE]", "env-execute-job")
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("ExecuteCommand did not return in time")
	}

	if got := os.Getenv("EXECUTE_TEST_VALUE"); got != "process-value" {
		t.Fatalf("expected process env untouched, got %q", got)
	}
}

func TestExecuteCommand_UnknownJobLogsErrorWithoutExecuting(t *testing.T) {
	loadEnvTestJob(t)

	events := events.New(nil)
	cs := NewCommandService(events)

	done := make(chan struct{})
	go func() {
		cs.ExecuteCommand("echo should-not-run", "ghost-job")
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("ExecuteCommand did not return in time")
	}

	if _, stillSet := os.LookupEnv("EXECUTE_TEST_VALUE"); stillSet {
		t.Fatal("expected no job env to be set for an unknown job")
	}
}

func TestEnvironLookup(t *testing.T) {
	t.Setenv("FROM_PROCESS", "process-value")
	t.Setenv("OVERRIDE", "process-value")

	env := []string{
		"FROM_JOB=job-value",
		"OVERRIDE=job-first",
		"OVERRIDE=job-last",
	}
	lookup := environLookup(env)
	if value, _ := lookup("FROM_JOB"); value != "job-value" {
		t.Fatalf("expected job env value, got %q", value)
	}
	if value, _ := lookup("OVERRIDE"); value != "job-last" {
		t.Fatalf("expected last job env entry to win, got %q", value)
	}
	if value, _ := lookup("FROM_PROCESS"); value != "process-value" {
		t.Fatalf("expected process env fallback, got %q", value)
	}
	if value, ok := lookup("MISSING"); ok {
		t.Fatalf("expected unknown key to be missing, got %q", value)
	}

	processLookup := environLookup(nil)
	if value, _ := processLookup("OVERRIDE"); value != "process-value" {
		t.Fatalf("expected nil env to fall back to process env, got %q", value)
	}
}
