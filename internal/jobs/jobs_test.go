package jobs

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/spf13/viper"

	"github.com/flohoss/gocron/config"
	"github.com/flohoss/gocron/internal/events"
	"github.com/flohoss/gocron/internal/scheduler"
	"github.com/flohoss/gocron/internal/store"
	"github.com/flohoss/gocron/internal/store/sqlc"
)

func TestFormatTime_FormatsUnixMillis(t *testing.T) {
	ms := int64(1753900800000)
	got := formatTime(ms)
	want := time.UnixMilli(ms).Local().Format(time.DateTime)
	if got != want {
		t.Fatalf("formatTime(%d) = %q, want %q", ms, got, want)
	}
}

func TestFormatTime_HandlesZero(t *testing.T) {
	got := formatTime(0)
	if got != "1970-01-01 01:00:00" && got != "1970-01-01 00:00:00" {
		t.Fatalf("unexpected format for zero time: %q", got)
	}
}

func TestGenerateUniqueTimestamp_AlwaysIncrements(t *testing.T) {
	lastTimestamp = 0

	first := generateUniqueTimestamp()
	second := generateUniqueTimestamp()

	if second <= first {
		t.Fatalf("expected second > first, got first=%d second=%d", first, second)
	}
}

func TestGenerateUniqueTimestamp_IncrementsWhenSameMillisecond(t *testing.T) {
	lastTimestamp = time.Now().UnixMilli()

	a := generateUniqueTimestamp()
	b := generateUniqueTimestamp()

	if b != a+1 {
		t.Fatalf("expected b=a+1 when same ms, got a=%d b=%d", a, b)
	}
}

func TestGenerateUniqueTimestamp_ConcurrentCallsAreUnique(t *testing.T) {
	lastTimestamp = 0

	var wg sync.WaitGroup
	results := make(chan int64, 100)

	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results <- generateUniqueTimestamp()
		}()
	}

	wg.Wait()
	close(results)

	seen := make(map[int64]bool, 100)
	for ts := range results {
		if seen[ts] {
			t.Fatalf("duplicate timestamp generated: %d", ts)
		}
		seen[ts] = true
	}
}

func TestExecuteJobs_SendsEndPingOnlyWhenAllJobsSucceed(t *testing.T) {
	queries, cfg := setupTestDB(t)
	ctx, cancel := context.WithCancel(context.Background())

	healthcheck, pinged := newHealthcheckRecorder(t)
	cfg = loadJobsConfig(t, healthcheck)

	js := &JobService{
		cfg:       cfg,
		Queries:   queries,
		Events:    events.New(func(string) {}),
		jobCtx:    ctx,
		jobCancel: cancel,
	}

	succeeded, err := js.ExecuteJobs([]config.Job{
		{Name: "ping ok", Slug: "ping-ok", Commands: []string{"echo hello"}},
		{Name: "ping fail", Slug: "ping-fail", Commands: []string{"exit 1"}},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if succeeded {
		t.Fatal("expected ExecuteJobs to report failure")
	}

	paths := pinged()
	want := []string{"/start", "/failure"}
	if len(paths) != len(want) {
		t.Fatalf("unexpected pings: got %v want %v", paths, want)
	}
	for i, wantPath := range want {
		if paths[i] != wantPath {
			t.Fatalf("unexpected ping at %d: got %v want %v", i, paths, want)
		}
	}
}

func TestStartRunAndEndRun_PublishTruthfulIdleEvents(t *testing.T) {
	queries, cfg := setupTestDB(t)

	js := &JobService{cfg: cfg, Queries: queries, Events: events.New(func(string) {})}

	statusEvents, stopSubscribe := events.SubscribeStatus(js.Events)
	defer stopSubscribe()

	run, err := js.startRun(context.Background(), "idle probe", "idle-probe")
	if err != nil {
		t.Fatalf("failed to start run: %v", err)
	}

	select {
	case payload := <-statusEvents:
		var info events.EventInfo
		if err := json.Unmarshal(payload, &info); err != nil {
			t.Fatalf("failed to parse event: %v", err)
		}
		if info.Idle {
			t.Fatal("expected start event to report idle=false while the run is active")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no start event received")
	}

	run.StatusID = Finished.Int64()
	js.endRun(context.Background(), run)

	select {
	case payload := <-statusEvents:
		var info events.EventInfo
		if err := json.Unmarshal(payload, &info); err != nil {
			t.Fatalf("failed to parse event: %v", err)
		}
		if !info.Idle {
			t.Fatal("expected end event to report idle=true once the run finished")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no end event received")
	}
}

func TestExecuteJob_RunsWhileAnotherRunIsActive(t *testing.T) {
	queries, cfg := setupTestDB(t)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	cfg = loadJobsConfig(t, config.HealthCheck{})

	js := &JobService{
		cfg:       cfg,
		Queries:   queries,
		Events:    events.New(func(string) {}),
		jobCtx:    ctx,
		jobCancel: cancel,
	}

	if _, err := queries.CreateRun(context.Background(), sqlc.CreateRunParams{
		JobName:   "busy job",
		JobSlug:   "busy-job",
		StatusID:  Running.Int64(),
		StartTime: time.Now().UnixMilli(),
	}); err != nil {
		t.Fatalf("failed to create run: %v", err)
	}
	js.activeBatches = 1

	if !js.ExecuteJob(&config.Job{Name: "manual", Slug: "manual", Commands: []string{"echo hi"}}) {
		t.Fatal("expected a manual run to execute even while another run is active")
	}

	runs, err := queries.GetRuns(context.Background(), sqlc.GetRunsParams{Before: math.MaxInt64, JobSlug: "manual", Limit: 1})
	if err != nil {
		t.Fatalf("failed to get runs: %v", err)
	}
	if len(runs) == 0 || runs[0].StatusID != Finished.Int64() {
		t.Fatalf("expected the manual run to finish, got %+v", runs)
	}
}

// The frontend relies on status_id in mid-run SSE events to show the running
// spinner. A run must not report Finished until every command has run.
func TestExecuteJob_StaysRunningInEventsUntilAllCommandsFinish(t *testing.T) {
	queries, cfg := setupTestDB(t)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	js := &JobService{
		cfg:       cfg,
		Queries:   queries,
		Events:    events.New(func(string) {}),
		jobCtx:    ctx,
		jobCancel: cancel,
	}

	statusEvents, stopSubscribe := events.SubscribeStatus(js.Events)
	defer stopSubscribe()

	job := &config.Job{
		Name:     "multi command",
		Slug:     "multi-command",
		Commands: []string{"echo one", "echo two"},
	}
	if !js.ExecuteJob(job) {
		t.Fatal("expected the run to succeed")
	}

	var statuses []int64
	for {
		var payload struct {
			Run *RunView `json:"run"`
		}
		select {
		case raw := <-statusEvents:
			if err := json.Unmarshal(raw, &payload); err != nil {
				t.Fatalf("failed to parse event: %v", err)
			}
			if payload.Run != nil {
				statuses = append(statuses, payload.Run.StatusID)
			}
		default:
			goto collected
		}
	}

collected:
	if len(statuses) < 2 {
		t.Fatalf("expected status events with run payloads, got %v", statuses)
	}
	for i, status := range statuses[:len(statuses)-1] {
		if status == Finished.Int64() {
			t.Fatalf("event %d reported Finished before the run ended: %v", i, statuses)
		}
	}
	if statuses[len(statuses)-1] != Finished.Int64() {
		t.Fatalf("expected the final event to report Finished, got %v", statuses)
	}
}

func TestExecuteJob_SkipsEndPingOnFailure(t *testing.T) {
	queries, cfg := setupTestDB(t)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	healthcheck, pinged := newHealthcheckRecorder(t)
	cfg = loadJobsConfig(t, healthcheck)

	js := &JobService{
		cfg:       cfg,
		Queries:   queries,
		Events:    events.New(func(string) {}),
		jobCtx:    ctx,
		jobCancel: cancel,
	}

	if js.ExecuteJob(&config.Job{Name: "fail", Slug: "fail", Commands: []string{"exit 1"}}) {
		t.Fatal("expected the run to report failure")
	}

	paths := pinged()
	want := []string{"/start", "/failure"}
	if len(paths) != len(want) || paths[0] != want[0] || paths[1] != want[1] {
		t.Fatalf("unexpected pings: got %v want %v", paths, want)
	}
}

func TestExecuteJobs_ParallelRunsListedJobsConcurrently(t *testing.T) {
	queries, _ := setupTestDB(t)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	cfg := loadJobsConfigWithParallel(t, config.HealthCheck{}, []config.ParallelBucket{{Name: "Waiters", Jobs: []string{"waiter", "creator"}}})
	js := &JobService{
		cfg:       cfg,
		Queries:   queries,
		Events:    events.New(func(string) {}),
		jobCtx:    ctx,
		jobCancel: cancel,
	}

	marker := filepath.Join(t.TempDir(), "started")
	timeout := 3 * time.Second
	succeeded, err := js.ExecuteJobs([]config.Job{
		{
			Name:     "waiter",
			Slug:     "waiter",
			Timeout:  &timeout,
			Commands: []string{fmt.Sprintf("while [ ! -f %q ]; do sleep 0.05; done", marker)},
		},
		{
			Name:     "creator",
			Slug:     "creator",
			Timeout:  &timeout,
			Commands: []string{fmt.Sprintf("touch %q", marker)},
		},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !succeeded {
		t.Fatal("expected both jobs to succeed when running in parallel")
	}
}

func TestExecuteJobs_UnlistedJobsStillRunSequentially(t *testing.T) {
	queries, _ := setupTestDB(t)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	cfg := loadJobsConfigWithParallel(t, config.HealthCheck{})
	js := &JobService{
		cfg:       cfg,
		Queries:   queries,
		Events:    events.New(func(string) {}),
		jobCtx:    ctx,
		jobCancel: cancel,
	}

	start := time.Now()
	succeeded, err := js.ExecuteJobs([]config.Job{
		{
			Name:     "unlisted one",
			Slug:     "unlisted-one",
			Commands: []string{"sleep 0.3"},
		},
		{
			Name:     "unlisted two",
			Slug:     "unlisted-two",
			Commands: []string{"sleep 0.3"},
		},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !succeeded {
		t.Fatal("expected unlisted jobs to succeed")
	}
	if elapsed := time.Since(start); elapsed < 500*time.Millisecond {
		t.Fatalf("expected unlisted jobs to run sequentially (>= 600ms), finished in %s", elapsed)
	}
}

func TestExecuteJobs_ParallelKeepsJobEnvironmentsIsolated(t *testing.T) {
	queries, _ := setupTestDB(t)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	cfg := loadJobsConfigWithParallel(t, config.HealthCheck{}, []config.ParallelBucket{{Name: "Env", Jobs: []string{"parallel-env-a", "parallel-env-b"}}})
	js := &JobService{
		cfg:       cfg,
		Queries:   queries,
		Events:    events.New(func(string) {}),
		jobCtx:    ctx,
		jobCancel: cancel,
	}

	t.Setenv("SHARED_PARALLEL_VAR", "process")
	succeeded, err := js.ExecuteJobs([]config.Job{
		{
			Name:     "parallel env a",
			Slug:     "parallel-env-a",
			Envs:     []config.Env{{Key: "SHARED_PARALLEL_VAR", Value: "a"}},
			Commands: []string{`test "$SHARED_PARALLEL_VAR" = a && echo env-a`},
		},
		{
			Name:     "parallel env b",
			Slug:     "parallel-env-b",
			Envs:     []config.Env{{Key: "SHARED_PARALLEL_VAR", Value: "b"}},
			Commands: []string{`test "$SHARED_PARALLEL_VAR" = b && echo env-b`},
		},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !succeeded {
		t.Fatal("expected each parallel job to see its own environment")
	}
	if got := os.Getenv("SHARED_PARALLEL_VAR"); got != "process" {
		t.Fatalf("process env changed: got %q want %q", got, "process")
	}

	for _, tc := range []struct{ slug, output string }{
		{"parallel-env-a", "env-a"},
		{"parallel-env-b", "env-b"},
	} {
		runs, err := queries.GetRuns(context.Background(), sqlc.GetRunsParams{Before: math.MaxInt64, JobSlug: tc.slug, Limit: 1})
		if err != nil {
			t.Fatalf("GetRuns(%s): %v", tc.slug, err)
		}
		if len(runs) != 1 || runs[0].StatusID != Finished.Int64() {
			t.Fatalf("expected one finished run for %s, got %+v", tc.slug, runs)
		}
		logs, err := queries.ListLogsByRunIDs(context.Background(), []int64{runs[0].ID})
		if err != nil {
			t.Fatalf("ListLogsByRunIDs(%s): %v", tc.slug, err)
		}
		found := false
		for _, log := range logs {
			if strings.Contains(log.Message, tc.output) {
				found = true
			}
		}
		if !found {
			t.Fatalf("expected run for %s to log %q, got %+v", tc.slug, tc.output, logs)
		}
	}
}

func TestExecuteJobs_SkipsBucketWhenAnotherBucketIsActive(t *testing.T) {
	queries, _ := setupTestDB(t)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	cfg := loadJobsConfigWithParallel(
		t,
		config.HealthCheck{},
		[]config.ParallelBucket{
			{Name: "A", Jobs: []string{"bucket-a-one", "bucket-a-two"}},
			{Name: "B", Jobs: []string{"bucket-b-one", "bucket-b-two"}},
		},
	)
	js := &JobService{
		cfg:       cfg,
		Queries:   queries,
		Events:    events.New(func(string) {}),
		jobCtx:    ctx,
		jobCancel: cancel,
	}

	started := filepath.Join(t.TempDir(), "started")
	firstDone := make(chan error, 1)
	go func() {
		_, err := js.ExecuteJobs([]config.Job{
			{Name: "bucket a one", Slug: "bucket-a-one", Commands: []string{fmt.Sprintf("touch %q; sleep 0.5", started)}},
			{Name: "bucket a two", Slug: "bucket-a-two", Commands: []string{"echo bucket-a-two"}},
		})
		firstDone <- err
	}()

	deadline := time.Now().Add(3 * time.Second)
	for {
		if _, err := os.Stat(started); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("first bucket did not start")
		}
		time.Sleep(10 * time.Millisecond)
	}

	if _, err := js.ExecuteJobs([]config.Job{
		{Name: "bucket b one", Slug: "bucket-b-one", Commands: []string{"echo bucket-b-one"}},
		{Name: "bucket b two", Slug: "bucket-b-two", Commands: []string{"echo bucket-b-two"}},
	}); !errors.Is(err, ErrRunActive) {
		t.Fatalf("expected the second bucket to be skipped, got %v", err)
	}

	select {
	case err := <-firstDone:
		if err != nil {
			t.Fatalf("unexpected error from first bucket: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("first bucket did not finish")
	}
}

func TestExecuteJobs_ParallelBucketsInSameBatchRunSequentially(t *testing.T) {
	queries, _ := setupTestDB(t)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	cfg := loadJobsConfigWithParallel(
		t,
		config.HealthCheck{},
		[]config.ParallelBucket{
			{Name: "A", Jobs: []string{"bucket-a-one"}},
			{Name: "B", Jobs: []string{"bucket-b-one"}},
		},
	)
	js := &JobService{
		cfg:       cfg,
		Queries:   queries,
		Events:    events.New(func(string) {}),
		jobCtx:    ctx,
		jobCancel: cancel,
	}

	dir := t.TempDir()
	aDone := filepath.Join(dir, "a-done")
	bStarted := filepath.Join(dir, "b-started")
	succeeded, err := js.ExecuteJobs([]config.Job{
		{Name: "bucket b one", Slug: "bucket-b-one", Commands: []string{fmt.Sprintf("test -f %q && touch %q", aDone, bStarted)}},
		{Name: "bucket a one", Slug: "bucket-a-one", Commands: []string{fmt.Sprintf("sleep 0.2; touch %q", aDone)}},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !succeeded {
		t.Fatal("expected bucket B to start after bucket A finished")
	}
	if _, err := os.Stat(bStarted); err != nil {
		t.Fatalf("expected bucket B marker: %v", err)
	}
}

func TestExecuteJobs_DocumentedBucketMatrix(t *testing.T) {
	queries, _ := setupTestDB(t)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	cfg := loadJobsConfigWithParallel(t, config.HealthCheck{}, []config.ParallelBucket{
		{Name: "Nightly Backups", Jobs: []string{"Nightly Backup", "Nightly Cleanup"}},
		{Name: "Reports", Jobs: []string{"Report Export", "Nightly Cleanup"}},
	})
	js := &JobService{
		cfg:       cfg,
		Queries:   queries,
		Events:    events.New(func(string) {}),
		jobCtx:    ctx,
		jobCancel: cancel,
	}

	dir := t.TempDir()
	cleanupStarted := filepath.Join(dir, "cleanup-started")
	cleanupDone := filepath.Join(dir, "cleanup-done")
	backupDone := filepath.Join(dir, "backup-done")
	reportDone := filepath.Join(dir, "report-done")
	timeout := 3 * time.Second
	succeeded, err := js.ExecuteJobs([]config.Job{
		{
			Name:     "Health Ping",
			Slug:     "health-ping",
			Timeout:  &timeout,
			Commands: []string{fmt.Sprintf("test -f %q", reportDone)},
		},
		{
			Name:     "Report Export",
			Slug:     "report-export",
			Timeout:  &timeout,
			Commands: []string{fmt.Sprintf("test -f %q && test -f %q && touch %q", backupDone, cleanupDone, reportDone)},
		},
		{
			Name:     "Nightly Cleanup",
			Slug:     "nightly-cleanup",
			Timeout:  &timeout,
			Commands: []string{fmt.Sprintf("touch %q; sleep 0.1; touch %q", cleanupStarted, cleanupDone)},
		},
		{
			Name:     "Nightly Backup",
			Slug:     "nightly-backup",
			Timeout:  &timeout,
			Commands: []string{fmt.Sprintf("while [ ! -f %q ]; do sleep 0.05; done; touch %q", cleanupStarted, backupDone)},
		},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !succeeded {
		t.Fatal("expected the documented batch order to succeed")
	}

	runs, err := queries.GetRuns(context.Background(), sqlc.GetRunsParams{Before: math.MaxInt64, JobSlug: "nightly-cleanup", Limit: 5})
	if err != nil {
		t.Fatalf("GetRuns: %v", err)
	}
	if len(runs) != 1 {
		t.Fatalf("expected Nightly Cleanup to run once, got %d runs", len(runs))
	}
}

func TestExecuteJobs_SkipsBucketWhenSequentialBatchIsActive(t *testing.T) {
	queries, _ := setupTestDB(t)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	cfg := loadJobsConfigWithParallel(t, config.HealthCheck{}, []config.ParallelBucket{{Name: "A", Jobs: []string{"bucket-a-one"}}})
	js := &JobService{
		cfg:       cfg,
		Queries:   queries,
		Events:    events.New(func(string) {}),
		jobCtx:    ctx,
		jobCancel: cancel,
	}

	started := filepath.Join(t.TempDir(), "started")
	firstDone := make(chan error, 1)
	go func() {
		_, err := js.ExecuteJobs([]config.Job{
			{Name: "sequential", Slug: "sequential", Commands: []string{fmt.Sprintf("touch %q; sleep 0.4", started)}},
		})
		firstDone <- err
	}()

	deadline := time.Now().Add(3 * time.Second)
	for {
		if _, err := os.Stat(started); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("sequential batch did not start")
		}
		time.Sleep(10 * time.Millisecond)
	}

	if _, err := js.ExecuteJobs([]config.Job{{Name: "bucket a one", Slug: "bucket-a-one", Commands: []string{"echo bucket"}}}); !errors.Is(err, ErrRunActive) {
		t.Fatalf("expected bucket to be skipped while sequential batch runs, got %v", err)
	}
	if err := <-firstDone; err != nil {
		t.Fatalf("unexpected error from sequential batch: %v", err)
	}
}

func TestExecuteJobs_JobInMultipleBucketsRunsOnceInFirstBucket(t *testing.T) {
	queries, _ := setupTestDB(t)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	cfg := loadJobsConfigWithParallel(
		t,
		config.HealthCheck{},
		[]config.ParallelBucket{
			{Name: "A", Jobs: []string{"shared-job", "bucket-a-one"}},
			{Name: "B", Jobs: []string{"shared-job", "bucket-b-one"}},
		},
	)
	js := &JobService{
		cfg:       cfg,
		Queries:   queries,
		Events:    events.New(func(string) {}),
		jobCtx:    ctx,
		jobCancel: cancel,
	}

	// Bucket A's job waits for the shared job's marker, so the shared job must
	// run concurrently in bucket A rather than later in bucket B.
	sharedMarker := filepath.Join(t.TempDir(), "shared")
	timeout := 2 * time.Second
	succeeded, err := js.ExecuteJobs([]config.Job{
		{
			Name:     "shared job",
			Slug:     "shared-job",
			Timeout:  &timeout,
			Commands: []string{fmt.Sprintf("touch %q", sharedMarker)},
		},
		{
			Name:     "bucket a one",
			Slug:     "bucket-a-one",
			Timeout:  &timeout,
			Commands: []string{fmt.Sprintf("while [ ! -f %q ]; do sleep 0.05; done", sharedMarker)},
		},
		{
			Name:     "bucket b one",
			Slug:     "bucket-b-one",
			Timeout:  &timeout,
			Commands: []string{"echo bucket-b-one"},
		},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !succeeded {
		t.Fatal("expected both buckets to succeed")
	}

	runs, err := queries.GetRuns(context.Background(), sqlc.GetRunsParams{Before: math.MaxInt64, JobSlug: "shared-job", Limit: 5})
	if err != nil {
		t.Fatalf("GetRuns: %v", err)
	}
	if len(runs) != 1 {
		t.Fatalf("expected the shared job to run once, got %d runs", len(runs))
	}
	if got := len(js.cfg.BucketsForJob(cfg.JobByName("shared-job"))); got != 2 {
		t.Fatalf("expected shared job to be listed in both buckets, got %d", got)
	}
}

func TestExecuteJobs_RunsBucketGroupsBeforeSequentialJobs(t *testing.T) {
	queries, _ := setupTestDB(t)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	cfg := loadJobsConfigWithParallel(t, config.HealthCheck{}, []config.ParallelBucket{
		{Name: "A", Jobs: []string{"bucket-a-one"}},
	})
	js := &JobService{
		cfg:       cfg,
		Queries:   queries,
		Events:    events.New(func(string) {}),
		jobCtx:    ctx,
		jobCancel: cancel,
	}

	bucketMarker := filepath.Join(t.TempDir(), "bucket")
	succeeded, err := js.ExecuteJobs([]config.Job{
		{
			Name:     "sequential first",
			Slug:     "sequential-job",
			Commands: []string{fmt.Sprintf("test -f %q", bucketMarker)},
		},
		{
			Name:     "bucket a one",
			Slug:     "bucket-a-one",
			Commands: []string{fmt.Sprintf("sleep 0.2; touch %q", bucketMarker)},
		},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !succeeded {
		t.Fatal("expected bucket group to run before sequential jobs regardless of job order")
	}
}

func TestExecuteJobs_SkipsSequentialBatchWhenBucketIsActive(t *testing.T) {
	queries, _ := setupTestDB(t)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	cfg := loadJobsConfigWithParallel(t, config.HealthCheck{}, []config.ParallelBucket{{Name: "A", Jobs: []string{"bucket-a-one"}}})
	js := &JobService{
		cfg:       cfg,
		Queries:   queries,
		Events:    events.New(func(string) {}),
		jobCtx:    ctx,
		jobCancel: cancel,
	}

	started := filepath.Join(t.TempDir(), "started")
	firstDone := make(chan error, 1)
	go func() {
		_, err := js.ExecuteJobs([]config.Job{
			{Name: "bucket a one", Slug: "bucket-a-one", Commands: []string{fmt.Sprintf("touch %q; sleep 0.4", started)}},
		})
		firstDone <- err
	}()

	deadline := time.Now().Add(3 * time.Second)
	for {
		if _, err := os.Stat(started); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("bucket batch did not start")
		}
		time.Sleep(10 * time.Millisecond)
	}

	if _, err := js.ExecuteJobs([]config.Job{{Name: "sequential", Slug: "sequential", Commands: []string{"echo sequential"}}}); !errors.Is(err, ErrRunActive) {
		t.Fatalf("expected sequential batch to be skipped while bucket runs, got %v", err)
	}
	if err := <-firstDone; err != nil {
		t.Fatalf("unexpected error from bucket batch: %v", err)
	}

	runs, err := queries.GetRuns(context.Background(), sqlc.GetRunsParams{Before: math.MaxInt64, JobSlug: "sequential", Limit: 1})
	if err != nil {
		t.Fatalf("GetRuns: %v", err)
	}
	if len(runs) != 0 {
		t.Fatalf("expected the skipped sequential batch to have no runs, got %+v", runs)
	}
}

func TestExecuteJobs_SendsBusyStateForWholeBatch(t *testing.T) {
	queries, cfg := setupTestDB(t)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	cfg = loadJobsConfig(t, config.HealthCheck{})

	js := &JobService{
		cfg:       cfg,
		Queries:   queries,
		Events:    events.New(func(string) {}),
		jobCtx:    ctx,
		jobCancel: cancel,
	}

	statusEvents, stopSubscribe := events.SubscribeStatus(js.Events)
	defer stopSubscribe()

	if _, err := js.ExecuteJobs([]config.Job{
		{Name: "batch one", Slug: "batch-one", Commands: []string{"echo one"}},
		{Name: "batch two", Slug: "batch-two", Commands: []string{"echo two"}},
	}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	var idles []bool
	for {
		var received bool
		select {
		case payload := <-statusEvents:
			var info events.EventInfo
			if err := json.Unmarshal(payload, &info); err != nil {
				t.Fatalf("failed to parse event: %v", err)
			}
			idles = append(idles, info.Idle)
			received = true
		default:
		}
		if !received {
			break
		}
	}

	if len(idles) == 0 {
		t.Fatal("expected status events for the batch")
	}
	for i, idle := range idles[:len(idles)-1] {
		if idle {
			t.Fatalf("event %d of %d reported idle=true mid-batch: %v", i, len(idles), idles)
		}
	}
	if !idles[len(idles)-1] {
		t.Fatalf("expected the final event to report idle=true: %v", idles)
	}
}

func TestExecuteJobs_SendsEndPingOnSuccess(t *testing.T) {
	queries, cfg := setupTestDB(t)
	ctx, cancel := context.WithCancel(context.Background())

	healthcheck, pinged := newHealthcheckRecorder(t)
	cfg = loadJobsConfig(t, healthcheck)

	js := &JobService{
		cfg:       cfg,
		Queries:   queries,
		Events:    events.New(func(string) {}),
		jobCtx:    ctx,
		jobCancel: cancel,
	}

	succeeded, err := js.ExecuteJobs([]config.Job{{Name: "ping ok", Slug: "ping-ok", Commands: []string{"echo hello"}}})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !succeeded {
		t.Fatal("expected ExecuteJobs to report success")
	}

	paths := pinged()
	want := []string{"/start", "/end"}
	if len(paths) != len(want) {
		t.Fatalf("unexpected pings: got %v want %v", paths, want)
	}
	for i, wantPath := range want {
		if paths[i] != wantPath {
			t.Fatalf("unexpected ping at %d: got %v want %v", i, paths, want)
		}
	}
}

func TestExecuteJobs_SkipsWhenNotIdle(t *testing.T) {
	queries, _ := setupTestDB(t)
	cfg := loadJobsConfig(t, config.HealthCheck{})
	js := &JobService{
		cfg:       cfg,
		Queries:   queries,
		jobCtx:    context.Background(),
		jobCancel: func() {},
	}

	js.jobMu.Lock()
	js.activeBatches = 1
	js.jobMu.Unlock()

	jobs := []config.Job{{Name: "busy job", Slug: "busy-job", Commands: []string{"echo busy"}}}
	if _, err := js.ExecuteJobs(jobs); !errors.Is(err, ErrRunActive) {
		t.Fatalf("expected ErrRunActive when a run is active, got %v", err)
	}
}

// Scheduled execution receives its job batch from the cron scheduler, so the
// manual-selection disabled state must not filter it out.
func TestExecuteJobs_RunsSelectionDisabledJobs(t *testing.T) {
	queries, _ := setupTestDB(t)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	cfg := loadJobsConfig(t, config.HealthCheck{})
	js := &JobService{
		cfg:       cfg,
		Queries:   queries,
		Events:    events.New(func(string) {}),
		jobCtx:    ctx,
		jobCancel: cancel,
	}

	succeeded, err := js.ExecuteJobs([]config.Job{{
		Name:     "Cron Disabled Selection",
		Slug:     "cron-disabled-selection",
		Disabled: true,
		Commands: []string{"echo cron"},
	}})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !succeeded {
		t.Fatal("expected the scheduled job to run")
	}

	runs, err := queries.GetRuns(context.Background(), sqlc.GetRunsParams{Before: math.MaxInt64, JobSlug: "cron-disabled-selection", Limit: 1})
	if err != nil {
		t.Fatalf("GetRuns: %v", err)
	}
	if len(runs) != 1 || runs[0].StatusID != Finished.Int64() {
		t.Fatalf("expected one finished run for the selection-disabled job, got %+v", runs)
	}
}

func TestRunAllJobs_SkipsSelectionDisabledJobs(t *testing.T) {
	queries, _ := setupTestDB(t)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	cfg := loadJobsConfigWithParallel(t, config.HealthCheck{}, []config.ParallelBucket{
		{Name: "Jobs", Jobs: []string{"selected-job", "unselected-job"}},
	})
	for _, name := range []string{"Config Load Job", "unselected-job"} {
		if err := cfg.SetJobStates([]config.JobState{{Name: name, Disabled: true}}); err != nil {
			t.Fatalf("SetJobStates(%q): %v", name, err)
		}
	}

	js := &JobService{
		cfg:       cfg,
		Queries:   queries,
		Events:    events.New(func(string) {}),
		jobCtx:    ctx,
		jobCancel: cancel,
	}
	if _, err := js.RunAllJobs(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	for _, tc := range []struct {
		slug string
		want int
	}{
		{slug: "selected-job", want: 1},
		{slug: "config-load-job", want: 0},
		{slug: "unselected-job", want: 0},
	} {
		runs, err := queries.GetRuns(context.Background(), sqlc.GetRunsParams{Before: math.MaxInt64, JobSlug: tc.slug, Limit: 1})
		if err != nil {
			t.Fatalf("GetRuns(%s): %v", tc.slug, err)
		}
		if len(runs) != tc.want {
			t.Fatalf("expected %d runs for %s, got %+v", tc.want, tc.slug, runs)
		}
	}
}

func setupSQLiteTestConfig(t *testing.T, dir, name string) (string, *config.Store) {
	t.Helper()

	v := viper.New()
	v.Set("log_level", "info")
	v.Set("time_zone", "UTC")
	v.Set("delete_runs_after_days", 0)
	v.Set("db.location", dir)
	v.Set("db.name", name)
	v.Set("server.address", "127.0.0.1")
	v.Set("server.port", 8156)
	v.Set("terminal.allow_all_commands", true)

	cfg := config.NewStore(filepath.Join(dir, "config.yaml"))
	if err := cfg.Load(v); err != nil {
		t.Fatalf("failed to load config: %v", err)
	}

	return filepath.Join(dir, name), cfg
}

func openTestSQLite(t *testing.T, cfg *config.Store) *sql.DB {
	t.Helper()

	db, err := store.Open(cfg)
	if err != nil {
		t.Fatalf("failed to setup SQLite: %v", err)
	}
	t.Cleanup(func() { db.Close() })

	return db
}

func setupTestDB(t *testing.T) (*sqlc.Queries, *config.Store) {
	t.Helper()

	_, cfg := setupSQLiteTestConfig(t, t.TempDir(), "test.sqlite")
	db := openTestSQLite(t, cfg)
	queries := sqlc.New(db)
	t.Cleanup(func() { queries.StopRunning(context.Background()) })

	return queries, cfg
}

func newHealthcheckRecorder(t *testing.T) (config.HealthCheck, func() []string) {
	t.Helper()

	var mu sync.Mutex
	var paths []string
	srv := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.URL.Path)
		mu.Unlock()
	}))

	originalTransport := http.DefaultTransport
	http.DefaultTransport = srv.Client().Transport
	t.Cleanup(func() { http.DefaultTransport = originalTransport })

	healthCheck := config.HealthCheck{
		Type:    http.MethodPost,
		Start:   config.Url{Url: srv.URL + "/start"},
		End:     config.Url{Url: srv.URL + "/end"},
		Failure: config.Url{Url: srv.URL + "/failure"},
	}

	return healthCheck, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), paths...)
	}
}

func loadJobsConfig(t *testing.T, healthcheck config.HealthCheck) *config.Store {
	t.Helper()
	return loadJobsConfigWithParallel(t, healthcheck)
}

func loadJobsConfigWithParallel(t *testing.T, healthcheck config.HealthCheck, parallelBuckets ...[]config.ParallelBucket) *config.Store {
	t.Helper()

	flatBuckets := make([]config.ParallelBucket, 0, len(parallelBuckets))
	for _, bucket := range parallelBuckets {
		flatBuckets = append(flatBuckets, bucket...)
	}

	jobs := []map[string]any{{
		"name":     "Config Load Job",
		"commands": []string{"echo hello"},
	}}
	seen := map[string]struct{}{}
	for _, bucket := range flatBuckets {
		for _, name := range bucket.Jobs {
			if _, exists := seen[name]; exists {
				continue
			}
			seen[name] = struct{}{}
			jobs = append(jobs, map[string]any{
				"name":     name,
				"commands": []string{"echo hello"},
			})
		}
	}

	buckets := make([]map[string]any, 0, len(flatBuckets))
	for _, bucket := range flatBuckets {
		buckets = append(buckets, map[string]any{
			"name": bucket.Name,
			"jobs": bucket.Jobs,
		})
	}

	v := viper.New()
	v.Set("log_level", "info")
	v.Set("time_zone", "UTC")
	v.Set("delete_runs_after_days", 0)
	v.Set("server.address", "127.0.0.1")
	v.Set("server.port", 8156)
	v.Set("terminal.allow_all_commands", true)
	v.Set("healthcheck", healthcheck)
	v.Set("execution.parallel", buckets)
	v.Set("jobs", jobs)

	cfg := config.NewStore("")
	if err := cfg.Load(v); err != nil {
		t.Fatalf("failed to load config: %v", err)
	}
	return cfg
}

func TestStopRunning_MarksRunningAsCanceled(t *testing.T) {
	queries, _ := setupTestDB(t)

	run, err := queries.CreateRun(context.Background(), sqlc.CreateRunParams{
		JobName:   "test job",
		JobSlug:   "test-job",
		StatusID:  Running.Int64(),
		StartTime: time.Now().UnixMilli(),
	})
	if err != nil {
		t.Fatalf("failed to create run: %v", err)
	}

	if run.StatusID != Running.Int64() {
		t.Fatalf("expected running status, got %d", run.StatusID)
	}

	if err := queries.StopRunning(context.Background()); err != nil {
		t.Fatalf("failed to stop running: %v", err)
	}

	runs, err := queries.GetRuns(context.Background(), sqlc.GetRunsParams{
		Before:  math.MaxInt64,
		JobSlug: run.JobSlug,
		Limit:   1,
	})
	if err != nil {
		t.Fatalf("failed to get runs: %v", err)
	}
	if len(runs) == 0 {
		t.Fatal("expected at least one run")
	}
	if runs[0].StatusID != Canceled.Int64() {
		t.Fatalf("expected canceled status (%d), got %d", Canceled.Int64(), runs[0].StatusID)
	}
	if !runs[0].EndTime.Valid {
		t.Fatal("expected end_time to be set")
	}
}

func TestIsIdle_TrueWhenNoRunningJobs(t *testing.T) {
	queries, cfg := setupTestDB(t)

	js := &JobService{cfg: cfg, Queries: queries}
	if !js.IsIdle() {
		t.Fatal("expected idle when no running jobs")
	}
}

func TestIsIdle_FalseWhenJobRunning(t *testing.T) {
	queries, cfg := setupTestDB(t)

	_, err := queries.CreateRun(context.Background(), sqlc.CreateRunParams{
		JobName:   "running job",
		JobSlug:   "running-job",
		StatusID:  Running.Int64(),
		StartTime: time.Now().UnixMilli(),
	})
	if err != nil {
		t.Fatalf("failed to create run: %v", err)
	}

	js := &JobService{cfg: cfg, Queries: queries}
	if js.IsIdle() {
		t.Fatal("expected not idle when a job is running")
	}
}

func TestExecuteJob_Success(t *testing.T) {
	queries, cfg := setupTestDB(t)
	ctx, cancel := context.WithCancel(context.Background())

	js := &JobService{
		cfg:       cfg,
		Queries:   queries,
		Events:    events.New(func(string) {}),
		jobCtx:    ctx,
		jobCancel: cancel,
	}

	job := &config.Job{
		Name:     "test success",
		Slug:     "test-success",
		Commands: []string{"echo hello"},
	}

	_ = js.ExecuteJob(job)

	runs, err := queries.GetRuns(context.Background(), sqlc.GetRunsParams{
		Before:  math.MaxInt64,
		JobSlug: "test-success",
		Limit:   1,
	})
	if err != nil {
		t.Fatalf("failed to get runs: %v", err)
	}
	if len(runs) == 0 {
		t.Fatal("expected at least one run")
	}
	if runs[0].StatusID != Finished.Int64() {
		t.Fatalf("expected finished status, got %d", runs[0].StatusID)
	}
}

// A job env that overrides a variable gocron already has (like PATH) must
// only apply to that job's commands, not to gocron itself or later jobs.
func TestExecuteJob_KeepsProcessEnv(t *testing.T) {
	queries, cfg := setupTestDB(t)
	ctx, cancel := context.WithCancel(context.Background())
	t.Setenv("GOCRON_TEST_ENV", "process")

	js := &JobService{
		cfg:       cfg,
		Queries:   queries,
		Events:    events.New(func(string) {}),
		jobCtx:    ctx,
		jobCancel: cancel,
	}

	job := &config.Job{
		Name:     "test env",
		Slug:     "test-env",
		Envs:     []config.Env{{Key: "GOCRON_TEST_ENV", Value: "job-${GOCRON_TEST_ENV}"}},
		Commands: []string{`test "$GOCRON_TEST_ENV" = job-process`},
	}

	_ = js.ExecuteJob(job)

	runs, err := queries.GetRuns(context.Background(), sqlc.GetRunsParams{
		Before:  math.MaxInt64,
		JobSlug: "test-env",
		Limit:   1,
	})
	if err != nil {
		t.Fatalf("failed to get runs: %v", err)
	}
	if len(runs) == 0 || runs[0].StatusID != Finished.Int64() {
		t.Fatalf("expected finished run, got %+v", runs)
	}
	if got := os.Getenv("GOCRON_TEST_ENV"); got != "process" {
		t.Fatalf("process env changed: got %q want %q", got, "process")
	}
}

// Parallel buckets rely on job envs living only in the child process, so a
// variable defined by one job must stay invisible to the next job in the batch.
func TestExecuteJobs_JobEnvDoesNotLeakIntoNextJob(t *testing.T) {
	queries, cfg := setupTestDB(t)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	js := &JobService{
		cfg:       cfg,
		Queries:   queries,
		Events:    events.New(func(string) {}),
		jobCtx:    ctx,
		jobCancel: cancel,
	}

	succeeded, err := js.ExecuteJobs([]config.Job{
		{
			Name:     "leaks env",
			Slug:     "leaks-env",
			Envs:     []config.Env{{Key: "LEAK_TEST_ENV", Value: "from-first"}},
			Commands: []string{`test "$LEAK_TEST_ENV" = from-first`},
		},
		{
			Name:     "sees no env",
			Slug:     "sees-no-env",
			Commands: []string{`test -z "${LEAK_TEST_ENV:-}"`},
		},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !succeeded {
		t.Fatal("expected the job env to apply to the first job only")
	}

	for _, slug := range []string{"leaks-env", "sees-no-env"} {
		runs, err := queries.GetRuns(context.Background(), sqlc.GetRunsParams{Before: math.MaxInt64, JobSlug: slug, Limit: 1})
		if err != nil {
			t.Fatalf("GetRuns(%s): %v", slug, err)
		}
		if len(runs) != 1 || runs[0].StatusID != Finished.Int64() {
			t.Fatalf("expected one finished run for %s, got %+v", slug, runs)
		}
	}
}

func TestExecuteJob_Failure(t *testing.T) {
	queries, cfg := setupTestDB(t)
	ctx, cancel := context.WithCancel(context.Background())

	js := &JobService{
		cfg:       cfg,
		Queries:   queries,
		Events:    events.New(func(string) {}),
		jobCtx:    ctx,
		jobCancel: cancel,
	}

	job := &config.Job{
		Name:     "test failure",
		Slug:     "test-failure",
		Commands: []string{"exit 1"},
	}

	_ = js.ExecuteJob(job)

	runs, err := queries.GetRuns(context.Background(), sqlc.GetRunsParams{
		Before:  math.MaxInt64,
		JobSlug: "test-failure",
		Limit:   1,
	})
	if err != nil {
		t.Fatalf("failed to get runs: %v", err)
	}
	if len(runs) == 0 {
		t.Fatal("expected at least one run")
	}
	if runs[0].StatusID != Stopped.Int64() {
		t.Fatalf("expected stopped status, got %d", runs[0].StatusID)
	}
}

func TestListRuns_AcceptsJobName(t *testing.T) {
	queries, _ := setupTestDB(t)
	ctx, cancel := context.WithCancel(context.Background())
	healthcheck, _ := newHealthcheckRecorder(t)
	cfg := loadJobsConfig(t, healthcheck)

	js := &JobService{
		cfg:       cfg,
		Queries:   queries,
		Events:    events.New(func(string) {}),
		jobCtx:    ctx,
		jobCancel: cancel,
	}

	_ = js.ExecuteJob(cfg.JobByName("config-load-job"))

	for _, name := range []string{"config-load-job", "Config Load Job"} {
		runs, err := js.ListRuns(name, 5, 0)
		if err != nil {
			t.Fatalf("ListRuns(%q): unexpected error %v", name, err)
		}
		if len(runs) != 1 {
			t.Fatalf("ListRuns(%q): expected 1 run, got %d", name, len(runs))
		}
	}
}

func TestChangeJobs_UpdatesSelectionAndReportsMissingJob(t *testing.T) {
	cfg := loadJobsConfig(t, config.HealthCheck{})
	js := &JobService{cfg: cfg}

	if err := js.ChangeJobs([]config.JobState{{Name: "Config Load Job", Disabled: true}}); err != nil {
		t.Fatalf("unexpected error updating the job: %v", err)
	}
	if job := cfg.JobByName("config-load-job"); job == nil || !job.Disabled {
		t.Fatalf("expected the job to be selection-disabled, got %+v", job)
	}
	if err := js.ChangeJobs([]config.JobState{{Name: "missing-job", Disabled: true}}); !errors.Is(err, ErrJobNotFound) {
		t.Fatalf("expected ErrJobNotFound for a missing job, got %v", err)
	}
}

func TestListJobs_IncludesRunDetailsAndBuckets(t *testing.T) {
	queries, _ := setupTestDB(t)
	cfg := loadJobsConfigWithParallel(t, config.HealthCheck{}, []config.ParallelBucket{
		{Name: "Backups", Jobs: []string{"backup-job"}},
	})
	js := &JobService{cfg: cfg, Queries: queries}

	run, err := queries.CreateRun(context.Background(), sqlc.CreateRunParams{
		JobName:   "backup-job",
		JobSlug:   "backup-job",
		StatusID:  Finished.Int64(),
		StartTime: time.Now().UnixMilli(),
	})
	if err != nil {
		t.Fatalf("failed to create run: %v", err)
	}

	jobViews, err := js.ListJobs()
	if err != nil {
		t.Fatalf("ListJobs: %v", err)
	}
	var backup *JobView
	for i := range jobViews {
		if jobViews[i].Slug == "backup-job" {
			backup = &jobViews[i]
			break
		}
	}
	if backup == nil {
		t.Fatal("expected the backup job in the job list")
	}
	if len(backup.Runs) != 1 || backup.Runs[0].ID != run.ID {
		t.Fatalf("expected the job to include its latest run, got %+v", backup.Runs)
	}
	if !slices.Equal(backup.Buckets, []string{"Backups"}) {
		t.Fatalf("expected bucket membership to be included, got %v", backup.Buckets)
	}
}

func TestListRuns_PagesOlderRunsWithBeforeCursor(t *testing.T) {
	queries, _ := setupTestDB(t)
	cfg := loadJobsConfig(t, config.HealthCheck{})
	js := &JobService{cfg: cfg, Queries: queries}

	base := time.Now().Add(-time.Hour).UnixMilli()
	runIDs := make([]int64, 0, 7)
	for i := range 7 {
		run, err := queries.CreateRun(context.Background(), sqlc.CreateRunParams{
			JobName:   "Config Load Job",
			JobSlug:   "config-load-job",
			StatusID:  Finished.Int64(),
			StartTime: base + int64(i)*1000,
		})
		if err != nil {
			t.Fatalf("failed to create run %d: %v", i, err)
		}
		runIDs = append(runIDs, run.ID)
	}
	for _, idx := range []int{1, 5} {
		if _, err := queries.CreateLog(context.Background(), sqlc.CreateLogParams{
			CreatedAt:  base + int64(idx)*1000 + 1,
			RunID:      runIDs[idx],
			SeverityID: int64(Info),
			Message:    fmt.Sprintf("log-%d", idx),
		}); err != nil {
			t.Fatalf("failed to create log for run %d: %v", idx, err)
		}
	}

	firstPage, err := js.ListRuns("Config Load Job", 3, 0)
	if err != nil {
		t.Fatalf("first page: %v", err)
	}
	wantRunIDs := []int64{runIDs[4], runIDs[5], runIDs[6]}
	if got := runViewIDs(firstPage); !slices.Equal(got, wantRunIDs) {
		t.Fatalf("first page IDs = %v, want %v", got, wantRunIDs)
	}
	if len(firstPage[1].Logs) != 1 || firstPage[1].Logs[0].Message != "log-5" {
		t.Fatalf("expected log on newest page run, got %+v", firstPage[1].Logs)
	}

	secondPage, err := js.ListRuns("Config Load Job", 3, firstPage[0].StartTimeUnix)
	if err != nil {
		t.Fatalf("second page: %v", err)
	}
	wantRunIDs = []int64{runIDs[1], runIDs[2], runIDs[3]}
	if got := runViewIDs(secondPage); !slices.Equal(got, wantRunIDs) {
		t.Fatalf("second page IDs = %v, want %v", got, wantRunIDs)
	}
	if len(secondPage[0].Logs) != 1 || secondPage[0].Logs[0].Message != "log-1" {
		t.Fatalf("expected log on older run, got %+v", secondPage[0].Logs)
	}

	lastPage, err := js.ListRuns("Config Load Job", 3, secondPage[0].StartTimeUnix)
	if err != nil {
		t.Fatalf("last page: %v", err)
	}
	if got := runViewIDs(lastPage); !slices.Equal(got, []int64{runIDs[0]}) {
		t.Fatalf("last page IDs = %v, want [%d]", got, runIDs[0])
	}

	emptyPage, err := js.ListRuns("Config Load Job", 3, lastPage[0].StartTimeUnix)
	if err != nil {
		t.Fatalf("empty page: %v", err)
	}
	if len(emptyPage) != 0 {
		t.Fatalf("expected no runs before the oldest run, got %d", len(emptyPage))
	}
}

func runViewIDs(runs []RunView) []int64 {
	ids := make([]int64, 0, len(runs))
	for _, run := range runs {
		ids = append(ids, run.ID)
	}
	return ids
}

func TestExecuteJob_Canceled(t *testing.T) {
	queries, cfg := setupTestDB(t)
	ctx, cancel := context.WithCancel(context.Background())

	js := &JobService{
		cfg:       cfg,
		Queries:   queries,
		Events:    events.New(func(string) {}),
		jobCtx:    ctx,
		jobCancel: cancel,
	}

	job := &config.Job{
		Name:     "test canceled",
		Slug:     "test-canceled",
		Commands: []string{"sleep 30"},
	}

	go func() {
		time.Sleep(200 * time.Millisecond)
		cancel()
	}()

	_ = js.ExecuteJob(job)

	runs, err := queries.GetRuns(context.Background(), sqlc.GetRunsParams{
		Before:  math.MaxInt64,
		JobSlug: "test-canceled",
		Limit:   1,
	})
	if err != nil {
		t.Fatalf("failed to get runs: %v", err)
	}
	if len(runs) == 0 {
		t.Fatal("expected at least one run")
	}
	if runs[0].StatusID != Canceled.Int64() {
		t.Fatalf("expected canceled status, got %d", runs[0].StatusID)
	}
}

func TestShutdown_CancelsRunningJobs(t *testing.T) {
	for _, scheduled := range []bool{false, true} {
		t.Run(fmt.Sprintf("scheduled=%t", scheduled), func(t *testing.T) {
			queries, cfg := setupTestDB(t)
			ctx, cancel := context.WithCancel(context.Background())
			js := &JobService{cfg: cfg,
				Queries:   queries,
				Events:    events.New(func(string) {}),
				jobCtx:    ctx,
				jobCancel: cancel,
			}
			started := filepath.Join(t.TempDir(), "started")
			job := config.Job{
				Name:     "shutdown test",
				Slug:     "shutdown-test",
				Commands: []string{fmt.Sprintf("touch %q; exec sleep 30", started)},
			}
			jobDone := make(chan struct{})
			var once sync.Once
			execute := func() {
				once.Do(func() {
					defer close(jobDone)
					_, _ = js.ExecuteJobs([]config.Job{job})
				})
			}
			if scheduled {
				js.Scheduler = scheduler.New(time.UTC)
			}
			t.Cleanup(func() {
				cancel()
				if js.Scheduler != nil {
					<-js.Scheduler.Stop().Done()
				}
				select {
				case <-jobDone:
				case <-time.After(5 * time.Second):
					t.Error("job did not finish after cancellation")
				}
			})
			if scheduled {
				if err := js.Scheduler.Add("@every 1s", execute); err != nil {
					t.Fatal(err)
				}
			} else {
				go execute()
			}

			deadline := time.Now().Add(5 * time.Second)
			for {
				if _, err := os.Stat(started); err == nil {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("command did not start")
				}
				time.Sleep(10 * time.Millisecond)
			}

			stopped := make(chan struct{})
			go func() {
				js.Shutdown()
				close(stopped)
			}()
			select {
			case <-stopped:
			case <-time.After(2 * time.Second):
				cancel()
				<-stopped
				t.Fatal("shutdown waited for the command instead of canceling it")
			}

			runs, err := queries.GetRuns(context.Background(), sqlc.GetRunsParams{
				Before:  math.MaxInt64,
				JobSlug: job.Slug,
				Limit:   1,
			})
			if err != nil {
				t.Fatal(err)
			}
			if len(runs) != 1 {
				t.Fatalf("expected one run, got %d", len(runs))
			}
			if runs[0].StatusID != Canceled.Int64() || !runs[0].EndTime.Valid {
				t.Fatalf("expected a completed cancellation, got %+v", runs[0])
			}
		})
	}
}

func TestExecuteJob_Timeout(t *testing.T) {
	queries, cfg := setupTestDB(t)
	ctx, cancel := context.WithCancel(context.Background())

	js := &JobService{
		cfg:       cfg,
		Queries:   queries,
		Events:    events.New(func(string) {}),
		jobCtx:    ctx,
		jobCancel: cancel,
	}

	timeout := 1 * time.Second
	job := &config.Job{
		Name:     "test timeout",
		Slug:     "test-timeout",
		Timeout:  &timeout,
		Commands: []string{"sleep 30"},
	}

	_ = js.ExecuteJob(job)

	runs, err := queries.GetRuns(context.Background(), sqlc.GetRunsParams{
		Before:  math.MaxInt64,
		JobSlug: "test-timeout",
		Limit:   1,
	})
	if err != nil {
		t.Fatalf("failed to get runs: %v", err)
	}
	if len(runs) == 0 {
		t.Fatal("expected at least one run")
	}
	if runs[0].StatusID != Stopped.Int64() {
		t.Fatalf("expected stopped status (timeout), got %d", runs[0].StatusID)
	}
}

func TestDeleteOldRuns(t *testing.T) {
	queries, _ := setupTestDB(t)

	oldRun, err := queries.CreateRun(context.Background(), sqlc.CreateRunParams{
		JobName:   "old job",
		JobSlug:   "old-job",
		StatusID:  Finished.Int64(),
		StartTime: time.Now().AddDate(0, 0, -30).UnixMilli(),
	})
	if err != nil {
		t.Fatalf("failed to create old run: %v", err)
	}

	_, err = queries.CreateRun(context.Background(), sqlc.CreateRunParams{
		JobName:   "recent job",
		JobSlug:   "recent-job",
		StatusID:  Finished.Int64(),
		StartTime: time.Now().UnixMilli(),
	})
	if err != nil {
		t.Fatalf("failed to create recent run: %v", err)
	}

	err = queries.DeleteOldRuns(context.Background(), time.Now().AddDate(0, 0, -7).UnixMilli())
	if err != nil {
		t.Fatalf("failed to delete old runs: %v", err)
	}

	oldRuns, err := queries.GetRuns(context.Background(), sqlc.GetRunsParams{
		Before:  math.MaxInt64,
		JobSlug: oldRun.JobSlug,
		Limit:   10,
	})
	if err != nil {
		t.Fatalf("failed to get old runs: %v", err)
	}
	if len(oldRuns) != 0 {
		t.Fatalf("expected old run to be deleted, got %d runs", len(oldRuns))
	}
}

func TestDeleteObsoleteRuns(t *testing.T) {
	queries, _ := setupTestDB(t)

	obsoleteRun, err := queries.CreateRun(context.Background(), sqlc.CreateRunParams{
		JobName:   "obsolete job",
		JobSlug:   "obsolete-job",
		StatusID:  Finished.Int64(),
		StartTime: time.Now().UnixMilli(),
	})
	if err != nil {
		t.Fatalf("failed to create obsolete run: %v", err)
	}

	err = queries.DeleteObsoleteRuns(context.Background(), []string{
		"active-job",
	})
	if err != nil {
		t.Fatalf("failed to delete obsolete runs: %v", err)
	}

	obsoleteRuns, err := queries.GetRuns(context.Background(), sqlc.GetRunsParams{
		Before:  math.MaxInt64,
		JobSlug: obsoleteRun.JobSlug,
		Limit:   10,
	})
	if err != nil {
		t.Fatalf("failed to get obsolete runs: %v", err)
	}
	if len(obsoleteRuns) != 0 {
		t.Fatalf("expected obsolete run to be deleted, got %d runs", len(obsoleteRuns))
	}
}

func TestSetupSQLite_CreatesDatabaseInWriteAheadLogMode(t *testing.T) {
	dbPath, cfg := setupSQLiteTestConfig(t, t.TempDir(), "created.sqlite")
	db := openTestSQLite(t, cfg)

	if _, err := os.Stat(dbPath); err != nil {
		t.Fatalf("expected database file at %s: %v", dbPath, err)
	}

	var mode string
	if err := db.QueryRow("PRAGMA journal_mode").Scan(&mode); err != nil {
		t.Fatalf("failed to read journal mode: %v", err)
	}
	if mode != "wal" {
		t.Fatalf("expected WAL journal mode so readers do not block writers, got %q", mode)
	}
}

func TestGetDBLocation_RelativePath(t *testing.T) {
	tmpDir := t.TempDir()

	v := viper.New()
	v.Set("db.location", ".")
	v.Set("db.name", "test.db")
	v.Set("server.address", "127.0.0.1")
	v.Set("server.port", 8156)
	v.Set("log_level", "info")
	v.Set("time_zone", "UTC")
	v.Set("delete_runs_after_days", 0)
	v.Set("terminal.allow_all_commands", true)

	cfg := config.NewStore(filepath.Join(tmpDir, "config.yaml"))
	if err := cfg.Load(v); err != nil {
		t.Fatalf("failed to load config: %v", err)
	}

	loc := cfg.DBLocation()
	if loc != tmpDir {
		t.Fatalf("expected db location %s, got %s", tmpDir, loc)
	}

	name := cfg.DBName()
	if name != "test.db" {
		t.Fatalf("expected db name test.db, got %s", name)
	}
}

func TestListJobs_PropagatesDatabaseError(t *testing.T) {
	// An empty list clears the SPA's job list, so a failed read must not look
	// like "no jobs".
	_, cfg := setupSQLiteTestConfig(t, t.TempDir(), "closed.sqlite")
	db := openTestSQLite(t, cfg)

	js := &JobService{cfg: cfg, DB: db, Queries: sqlc.New(db), jobCtx: context.Background(), jobCancel: func() {}}
	if err := db.Close(); err != nil {
		t.Fatalf("failed to close database: %v", err)
	}

	jobs, err := js.ListJobs()
	if err == nil {
		t.Fatal("expected an error when the database is unavailable")
	}
	if jobs != nil {
		t.Fatalf("expected no jobs alongside the error, got %d", len(jobs))
	}
}

func TestStartJob_DispatchesExistingJobAndRejectsUnknown(t *testing.T) {
	queries, _ := setupTestDB(t)
	cfg := loadJobsConfig(t, config.HealthCheck{})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	js := &JobService{
		cfg:       cfg,
		Queries:   queries,
		Events:    events.New(func(string) {}),
		jobCtx:    ctx,
		jobCancel: cancel,
	}

	if err := js.StartJob("missing-job"); !errors.Is(err, ErrJobNotFound) {
		t.Fatalf("expected ErrJobNotFound for an unknown job, got %v", err)
	}

	if err := js.StartJob("Config Load Job"); err != nil {
		t.Fatalf("expected the configured job to start, got %v", err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for {
		runs, err := queries.GetRuns(context.Background(), sqlc.GetRunsParams{
			Before:  math.MaxInt64,
			JobSlug: "config-load-job",
			Limit:   1,
		})
		if err != nil {
			t.Fatalf("GetRuns: %v", err)
		}
		if len(runs) == 1 && runs[0].StatusID == Finished.Int64() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("expected the started job to finish, got %+v", runs)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestNewJobService_LoadsJobsAndRemovesOrphanedRuns(t *testing.T) {
	dir := t.TempDir()

	v := viper.New()
	v.Set("log_level", "info")
	v.Set("time_zone", "UTC")
	v.Set("delete_runs_after_days", 0)
	v.Set("db.location", dir)
	v.Set("db.name", "service.sqlite")
	v.Set("server.address", "127.0.0.1")
	v.Set("server.port", 8156)
	v.Set("terminal.allow_all_commands", true)
	v.Set("jobs", []map[string]any{{
		"name":     "Config Load Job",
		"commands": []string{"echo hello"},
	}})

	cfg := config.NewStore(filepath.Join(dir, "config.yaml"))
	if err := cfg.Load(v); err != nil {
		t.Fatalf("failed to load config: %v", err)
	}

	db, err := store.Open(cfg)
	if err != nil {
		t.Fatalf("failed to open database: %v", err)
	}
	orphan, err := sqlc.New(db).CreateRun(context.Background(), sqlc.CreateRunParams{
		JobName:   "removed job",
		JobSlug:   "removed-job",
		StatusID:  Running.Int64(),
		StartTime: time.Now().UnixMilli(),
	})
	if err != nil {
		t.Fatalf("failed to create orphaned run: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("failed to close database: %v", err)
	}

	js, err := NewJobService(cfg, events.New(func(string) {}))
	if err != nil {
		t.Fatalf("NewJobService: %v", err)
	}
	t.Cleanup(func() {
		js.Shutdown()
		js.Close()
	})

	if js.Scheduler == nil {
		t.Fatal("expected a scheduler to be configured")
	}
	runs, err := js.Queries.GetRuns(context.Background(), sqlc.GetRunsParams{
		Before:  math.MaxInt64,
		JobSlug: orphan.JobSlug,
		Limit:   1,
	})
	if err != nil {
		t.Fatalf("GetRuns: %v", err)
	}
	if len(runs) != 0 {
		t.Fatalf("expected the orphaned run to be removed, got %+v", runs)
	}
}

func TestClose_CheckpointsWriteAheadLogIntoDatabaseFile(t *testing.T) {
	// A stopped instance must leave db.sqlite self-contained, because that is
	// the file users copy when they back up their data.
	dbPath, cfg := setupSQLiteTestConfig(t, t.TempDir(), "checkpoint.sqlite")
	db := openTestSQLite(t, cfg)

	js := &JobService{cfg: cfg, DB: db, Queries: sqlc.New(db), Events: events.New(func(string) {})}
	if _, err := js.startRun(context.Background(), "checkpoint job", "checkpoint-job"); err != nil {
		t.Fatalf("failed to write a run: %v", err)
	}

	js.Close()

	for _, suffix := range []string{"-wal", "-shm"} {
		if _, err := os.Stat(dbPath + suffix); !os.IsNotExist(err) {
			t.Fatalf("expected %s to be checkpointed away, got err %v", dbPath+suffix, err)
		}
	}

	restored, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("failed to reopen database: %v", err)
	}
	defer restored.Close()

	var runs int
	if err := restored.QueryRow("SELECT COUNT(*) FROM runs").Scan(&runs); err != nil {
		t.Fatalf("failed to count runs: %v", err)
	}
	if runs != 1 {
		t.Fatalf("expected the run to survive in db.sqlite, got %d", runs)
	}
}
