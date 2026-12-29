package jobs

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"sync"
	"time"

	_ "github.com/glebarez/go-sqlite"

	"github.com/flohoss/gocron/config"
	"github.com/flohoss/gocron/internal/commands"
	"github.com/flohoss/gocron/internal/events"
	"github.com/flohoss/gocron/internal/healthcheck"
	"github.com/flohoss/gocron/internal/scheduler"
	"github.com/flohoss/gocron/internal/store"
	"github.com/flohoss/gocron/internal/store/sqlc"
)

var (
	ErrRunActive   = errors.New("a run is already active")
	ErrJobNotFound = errors.New("job not found")
)

func formatTime(startTime int64) string {
	return time.UnixMilli(startTime).Local().Format(time.DateTime)
}

var (
	lastTimestamp int64
	mu            sync.Mutex
)

func generateUniqueTimestamp() int64 {
	mu.Lock()
	defer mu.Unlock()

	now := time.Now().UnixMilli()
	if now <= lastTimestamp {
		lastTimestamp++
	} else {
		lastTimestamp = now
	}
	return lastTimestamp
}

type JobView struct {
	config.Job
	Buckets []string  `json:"buckets,omitempty"`
	Runs    []RunView `json:"runs"`
}

type RunView struct {
	ID            int64                      `json:"id"`
	JobName       string                     `json:"job_name"`
	StatusID      int64                      `json:"status_id"`
	StartTimeUnix int64                      `json:"start_time_unix"`
	StartTime     string                     `json:"start_time"`
	EndTime       string                     `json:"end_time"`
	Duration      string                     `json:"duration"`
	Logs          []sqlc.ListLogsByRunIDsRow `json:"logs"`
}

func newRunView(run sqlc.Run, logs []sqlc.ListLogsByRunIDsRow) RunView {
	endTime := ""
	var duration time.Duration
	if run.EndTime.Valid {
		endTime = formatTime(run.EndTime.Int64)
		duration = time.Duration(run.EndTime.Int64-run.StartTime) * time.Millisecond
	}

	return RunView{
		ID:            run.ID,
		JobName:       run.JobName,
		StatusID:      run.StatusID,
		StartTime:     formatTime(run.StartTime),
		StartTimeUnix: run.StartTime,
		EndTime:       endTime,
		Duration:      duration.Truncate(time.Second).String(),
		Logs:          logs,
	}
}

func NewJobService(cfg *config.Store, ev *events.Event) (*JobService, error) {
	db, err := store.Open(cfg)
	if err != nil {
		return nil, err
	}

	queries := sqlc.New(db)

	ctx, cancel := context.WithCancel(context.Background())
	js := &JobService{cfg: cfg, DB: db, Queries: queries, Events: ev, jobCtx: ctx, jobCancel: cancel}
	queries.StopRunning(context.Background())
	js.setupJobs()
	cfg.Watch(js.onConfigReload)

	return js, nil
}

func (js *JobService) onConfigReload() {
	js.setupJobs()
	jobList, err := js.ListJobs()
	if err != nil {
		slog.Error("Failed to list jobs after config reload", "error", err)
		return
	}
	js.Events.SendJobEvent(js.CanStartRun(), nil, jobList)

	slog.Info("Configuration reloaded",
		"jobs", len(js.cfg.Jobs()),
		"schedules", len(js.cfg.AllCrons()),
	)
}

func (js *JobService) setupJobs() {
	// stop any previous running scheduler without waiting for in-flight jobs
	if js.Scheduler != nil {
		_ = js.Scheduler.Stop()
	}

	js.Scheduler = scheduler.New(js.cfg.Location())
	cronJobs := js.cfg.AllCrons()
	for sTime := range cronJobs {
		if err := js.Scheduler.Add(sTime, func() {
			_, _ = js.ExecuteJobs(cronJobs[sTime])
		}); err != nil {
			slog.Error("Failed to schedule job, skipping", "cron", sTime, "error", err)
		}
	}

	if js.cfg.DeleteRunsAfterDays() > 0 {
		if err := js.Scheduler.Add("0 0 * * *", func() {
			js.Queries.DeleteOldRuns(context.Background(), time.Now().AddDate(0, 0, -js.cfg.DeleteRunsAfterDays()).UnixMilli())
		}); err != nil {
			slog.Error("Failed to schedule run cleanup", "error", err)
		}
	}
	// delete any orphaned runs inside the db for cleanup
	js.deleteOrphanedRuns()
}

type runStore interface {
	IsIdle(context.Context) (int64, error)
	CreateRun(context.Context, sqlc.CreateRunParams) (sqlc.Run, error)
	UpdateRun(context.Context, sqlc.UpdateRunParams) (sqlc.Run, error)
	CreateLog(context.Context, sqlc.CreateLogParams) (sqlc.Log, error)
	ListLogsByRunIDs(context.Context, []int64) ([]sqlc.ListLogsByRunIDsRow, error)
	GetRuns(context.Context, sqlc.GetRunsParams) ([]sqlc.Run, error)
	GetThreeRunsPerJobName(context.Context) ([]sqlc.GetThreeRunsPerJobNameRow, error)
	DeleteOldRuns(context.Context, int64) error
	DeleteObsoleteRuns(context.Context, []string) error
	StopRunning(context.Context) error
}

type JobService struct {
	cfg           *config.Store
	DB            *sql.DB
	Queries       runStore
	Scheduler     *scheduler.Scheduler
	Events        *events.Event
	jobCtx        context.Context
	jobCancel     context.CancelFunc
	jobMu         sync.Mutex
	activeBatches int
}

func (js *JobService) IsIdle() bool {
	res, _ := js.Queries.IsIdle(context.Background())
	return res == 1
}

func (js *JobService) CanStartRun() bool {
	js.jobMu.Lock()
	defer js.jobMu.Unlock()
	return js.activeBatches == 0 && js.IsIdle()
}

func (js *JobService) sendRunState() {
	if js.Events != nil {
		js.Events.SendJobEvent(js.CanStartRun(), nil, nil)
	}
}

func (js *JobService) Shutdown() {
	var schedulerDone <-chan struct{}
	if js.Scheduler != nil {
		schedulerDone = js.Scheduler.Stop().Done()
	}
	js.jobCancel()
	if schedulerDone != nil {
		<-schedulerDone
	}
	deadline := time.Now().Add(8 * time.Second)
	for {
		js.jobMu.Lock()
		running := js.activeBatches > 0
		js.jobMu.Unlock()
		if !running || time.Now().After(deadline) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	js.Queries.StopRunning(context.Background())
}

func (js *JobService) Close() {
	if err := js.DB.Close(); err != nil {
		slog.Error("Failed to close database", "error", err)
	}
}

func (js *JobService) deleteOrphanedRuns() {
	slugs := []string{}
	for _, job := range js.cfg.Jobs() {
		slugs = append(slugs, job.Slug)
	}
	js.Queries.DeleteObsoleteRuns(context.Background(), slugs)
}

func (js *JobService) ExecuteJobs(jobs []config.Job) (bool, error) {
	bucketGroups, sequentialJobs := js.groupJobs(jobs)
	if err := js.beginBatch(); err != nil {
		return false, err
	}
	defer js.endBatch()

	healthcheck.SendStart(js.cfg.Healthcheck())
	succeeded := true
	for _, group := range bucketGroups {
		if !js.runJobsConcurrently(group) {
			succeeded = false
		}
	}
	for _, job := range sequentialJobs {
		if !js.runJob(job) {
			succeeded = false
		}
	}
	if succeeded {
		healthcheck.SendEnd(js.cfg.Healthcheck())
	}
	return succeeded, nil
}

func (js *JobService) groupJobs(jobs []config.Job) ([][]*config.Job, []*config.Job) {
	buckets := js.cfg.ParallelBuckets()
	groupIndex := make(map[string]int, len(buckets))
	for idx, bucket := range buckets {
		for _, slug := range bucket.Jobs {
			if _, exists := groupIndex[slug]; !exists {
				groupIndex[slug] = idx
			}
		}
	}

	grouped := make([][]*config.Job, len(buckets))
	sequentialJobs := make([]*config.Job, 0, len(jobs))
	for i := range jobs {
		idx, ok := groupIndex[jobs[i].Slug]
		if !ok {
			sequentialJobs = append(sequentialJobs, &jobs[i])
			continue
		}
		grouped[idx] = append(grouped[idx], &jobs[i])
	}

	groups := make([][]*config.Job, 0, len(buckets))
	for _, group := range grouped {
		if len(group) > 0 {
			groups = append(groups, group)
		}
	}
	return groups, sequentialJobs
}

func (js *JobService) beginBatch() error {
	js.jobMu.Lock()
	if js.activeBatches > 0 || !js.IsIdle() {
		js.jobMu.Unlock()
		return ErrRunActive
	}
	js.activeBatches++
	js.jobMu.Unlock()
	js.sendRunState()
	return nil
}

func (js *JobService) endBatch() {
	js.jobMu.Lock()
	js.activeBatches--
	js.jobMu.Unlock()
	js.sendRunState()
}

func (js *JobService) runJobsConcurrently(jobs []*config.Job) bool {
	results := make(chan bool, len(jobs))
	var wg sync.WaitGroup

	for _, job := range jobs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results <- js.runJob(job)
		}()
	}

	wg.Wait()
	close(results)

	succeeded := true
	for jobSucceeded := range results {
		if !jobSucceeded {
			succeeded = false
		}
	}
	return succeeded
}

func (js *JobService) StartJob(name string) error {
	job := js.cfg.JobByName(name)
	if job == nil {
		return ErrJobNotFound
	}
	go js.ExecuteJob(job)
	return nil
}

func (js *JobService) ChangeJobs(states []config.JobState) error {
	if err := js.cfg.SetJobStates(states); err != nil {
		return ErrJobNotFound
	}
	return nil
}

func (js *JobService) RunAllJobs() (bool, error) {
	jobs := js.cfg.Jobs()
	selected := make([]config.Job, 0, len(jobs))
	for _, job := range jobs {
		if job.Disabled {
			continue
		}
		selected = append(selected, job)
	}
	return js.ExecuteJobs(selected)
}

func (js *JobService) ExecuteJob(job *config.Job) bool {
	healthcheck.SendStart(js.cfg.Healthcheck())
	succeeded := js.runJob(job)
	if succeeded {
		healthcheck.SendEnd(js.cfg.Healthcheck())
	}
	return succeeded
}

func (js *JobService) runJob(job *config.Job) bool {
	ctx := js.jobCtx

	run, err := js.startRun(ctx, job.Name, job.Slug)
	if err != nil {
		slog.Error(err.Error())
		healthcheck.SendFailure(js.cfg.Healthcheck())
		return false
	}

	envs := js.cfg.EnvsForJob(job)
	env := jobEnvironment(envs)

	js.writeLog(ctx, run, Debug, envKeysMessage(envs.Order))

	succeeded := true
	timeout := js.cfg.TimeoutForJob(job)
	retries := js.cfg.RetriesForJob(job)
	for _, command := range js.cfg.CommandsForJob(job) {
		severity := Debug
		js.writeLog(ctx, run, Debug, fmt.Sprintf("Executing command: %s", command))

		var out string
		var err error
		for attempt := 0; attempt <= retries; attempt++ {
			if attempt > 0 {
				js.writeLog(ctx, run, Debug, fmt.Sprintf("Retrying command (attempt %d/%d): %s", attempt, retries, command))
			}
			out, err = commands.ExecuteCommandWithEnv(ctx, command, timeout, env)
			if err == nil {
				break
			}
		}

		severity = Info
		if err != nil {
			if errors.Is(err, context.Canceled) {
				run.StatusID = Canceled.Int64()
				js.endRun(context.Background(), run)
				return false
			}
			severity = Error
			healthcheck.SendFailure(js.cfg.Healthcheck())
		}
		js.writeLog(ctx, run, severity, out)
		if err != nil {
			js.writeLog(ctx, run, Error, err.Error())
			succeeded = false
			run.StatusID = Stopped.Int64()
			if !job.DisableFailFast {
				break
			}
		}
	}

	if succeeded {
		run.StatusID = Finished.Int64()
	}
	js.endRun(ctx, run)
	return succeeded
}

func (js *JobService) ListJobs() ([]JobView, error) {
	jobs := js.cfg.Jobs()

	runs, err := js.Queries.GetThreeRunsPerJobName(context.Background())
	if err != nil {
		return nil, err
	}

	runsByJob := make(map[string][]RunView)
	for _, run := range runs {
		view := newRunView(sqlc.Run{
			ID:        run.ID,
			StatusID:  run.StatusID,
			StartTime: run.StartTime,
			EndTime:   run.EndTime,
		}, nil)
		runsByJob[run.JobName] = append(runsByJob[run.JobName], view)
	}

	result := make([]JobView, 0, len(jobs))
	for _, job := range jobs {
		result = append(result, JobView{
			Name:        job.Name,
			Slug:        job.Slug,
			Cron:        js.cfg.CronForJob(&job),
			DisableCron: job.DisableCron,
			Disabled:    job.Disabled,
			Buckets:     js.cfg.BucketsForJob(&job),
			Runs:        runsByJob[job.Name],
		})
	}

	return result, nil
}

func (js *JobService) ListRuns(name string, limit int64, before int64) ([]RunView, error) {
	job := js.cfg.JobByName(name)
	if job == nil {
		return nil, ErrJobNotFound
	}

	if before <= 0 {
		before = math.MaxInt64
	}

	runs, err := js.Queries.GetRuns(context.Background(), sqlc.GetRunsParams{JobSlug: job.Slug, Before: before, Limit: limit})
	if err != nil {
		return nil, fmt.Errorf("failed to get runs for job %s: %w", name, err)
	}

	if len(runs) == 0 {
		return []RunView{}, nil
	}

	runIDs := make([]int64, 0, len(runs))
	for _, run := range runs {
		runIDs = append(runIDs, run.ID)
	}

	allLogs, err := js.Queries.ListLogsByRunIDs(context.Background(), runIDs)
	if err != nil {
		return nil, fmt.Errorf("failed to get logs for runs: %w", err)
	}

	logsByRun := make(map[int64][]sqlc.ListLogsByRunIDsRow)
	for _, log := range allLogs {
		logsByRun[log.RunID] = append(logsByRun[log.RunID], log)
	}

	result := make([]RunView, 0, len(runs))
	for _, run := range runs {
		result = append(result, newRunView(run, logsByRun[run.ID]))
	}

	return result, nil
}

func (js *JobService) startRun(ctx context.Context, jobName string, jobSlug string) (*sqlc.Run, error) {
	run, err := js.Queries.CreateRun(ctx, sqlc.CreateRunParams{
		JobName:   jobName,
		JobSlug:   jobSlug,
		StatusID:  Running.Int64(),
		StartTime: time.Now().UnixMilli(),
	})
	if err != nil {
		return nil, err
	}
	js.Events.SendJobEvent(false, js.runView(ctx, &run), nil)
	return &run, nil
}

func (js *JobService) endRun(ctx context.Context, run *sqlc.Run) {
	updated, err := js.Queries.UpdateRun(ctx, sqlc.UpdateRunParams{
		StatusID: run.StatusID,
		EndTime:  sql.NullInt64{Int64: time.Now().UnixMilli(), Valid: true},
		ID:       run.ID,
	})
	if err != nil {
		slog.Error(err.Error())
		return
	}
	js.Events.SendJobEvent(js.CanStartRun(), js.runView(ctx, &updated), nil)
}

func (js *JobService) writeLog(ctx context.Context, run *sqlc.Run, severity Severity, message string) {
	_, err := js.Queries.CreateLog(ctx, sqlc.CreateLogParams{
		CreatedAt:  generateUniqueTimestamp(),
		RunID:      run.ID,
		SeverityID: int64(severity),
		Message:    message,
	})
	if err != nil {
		slog.Error(err.Error())
		return
	}
	js.Events.SendJobEvent(false, js.runView(ctx, run), nil)
}

func (js *JobService) runView(ctx context.Context, run *sqlc.Run) *RunView {
	logs, err := js.Queries.ListLogsByRunIDs(ctx, []int64{run.ID})
	if err != nil {
		slog.Error(err.Error())
		return nil
	}

	view := newRunView(*run, logs)
	return &view
}
