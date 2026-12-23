package jobs

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	_ "github.com/glebarez/go-sqlite"
	"github.com/labstack/echo/v5"

	"github.com/flohoss/gocron/config"
	"github.com/flohoss/gocron/internal/commands"
	"github.com/flohoss/gocron/internal/events"
	"github.com/flohoss/gocron/internal/healthcheck"
	"github.com/flohoss/gocron/internal/scheduler"
	"github.com/flohoss/gocron/internal/store"
	"github.com/flohoss/gocron/internal/store/sqlc"
)

const (
	DATE_FORMAT = "2006-01-02 15:04:05"
)

var (
	ErrRunActive   = errors.New("a run is already active")
	ErrJobNotFound = errors.New("job not found")
)

func formatTime(startTime int64) string {
	startSeconds := startTime / 1000
	t := time.Unix(startSeconds, 0).Local()
	return t.Format(DATE_FORMAT)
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
	Runs []RunView `json:"runs"`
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

type JobService struct {
	cfg        *config.Store
	DB         *sql.DB
	Queries    *sqlc.Queries
	Scheduler  *scheduler.Scheduler
	Events     *events.Event
	jobCtx     context.Context
	jobCancel  context.CancelFunc
	jobMu      sync.Mutex
	jobRunning bool
}

func (js *JobService) GetHandler() echo.HandlerFunc {
	return js.Events.GetHandler()
}

func (js *JobService) IsIdle() bool {
	res, _ := js.Queries.IsIdle(context.Background())
	return res == 1
}

func (js *JobService) CanStartRun() bool {
	js.jobMu.Lock()
	defer js.jobMu.Unlock()
	return !js.jobRunning && js.IsIdle()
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
		running := js.jobRunning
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
	js.jobMu.Lock()
	if js.jobRunning || !js.IsIdle() {
		js.jobMu.Unlock()
		return false, ErrRunActive
	}
	js.jobRunning = true
	js.jobMu.Unlock()
	defer func() {
		js.jobMu.Lock()
		js.jobRunning = false
		js.jobMu.Unlock()
		js.sendRunState()
	}()
	js.sendRunState()

	if len(jobs) == 0 {
		jobs = js.cfg.Jobs()
	}

	healthcheck.SendStart(js.cfg.Healthcheck())
	var succeeded = true
	for _, job := range jobs {
		if job.Disabled {
			continue
		}
		if !js.runJob(&job) {
			succeeded = false
		}
	}
	if succeeded {
		healthcheck.SendEnd(js.cfg.Healthcheck())
	}
	return succeeded, nil
}

func (js *JobService) StartJob(name string) error {
	job := js.cfg.JobByName(name)
	if job == nil {
		return ErrJobNotFound
	}
	go js.ExecuteJob(job)
	return nil
}

func (js *JobService) ChangeJob(action Action, name string) error {
	switch action {
	case DisableAll:
		js.cfg.DisableAllJobs()
	case EnableAll:
		js.cfg.EnableAllJobs()
	case EnableScheduled:
		js.cfg.EnableScheduledJobs()
	case EnableNonScheduled:
		js.cfg.EnableNonScheduledJobs()
	case Toggle:
		if err := js.cfg.ToggleDisabledJob(name); err != nil {
			return ErrJobNotFound
		}
	}
	return nil
}

func (js *JobService) RunAllJobs() (bool, error) {
	return js.ExecuteJobs(nil)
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
		} else if succeeded {
			run.StatusID = Finished.Int64()
		}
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
		endTime := ""
		var duration time.Duration
		if run.EndTime.Valid {
			endTime = formatTime(run.EndTime.Int64)
			duration = time.Duration(run.EndTime.Int64-run.StartTime) * time.Millisecond
		}
		runsByJob[run.JobName] = append(runsByJob[run.JobName],
			RunView{
				ID:            run.ID,
				StatusID:      run.StatusID,
				StartTime:     formatTime(run.StartTime),
				StartTimeUnix: run.StartTime,
				EndTime:       endTime,
				Duration:      duration.Truncate(time.Second).String(),
			})
	}

	result := make([]JobView, 0, len(jobs))
	for _, job := range jobs {
		result = append(result, JobView{
			Job: config.Job{
				Name:        job.Name,
				Slug:        job.Slug,
				Cron:        js.cfg.CronForJob(&job),
				DisableCron: job.DisableCron,
				Disabled:    job.Disabled,
			},
			Runs: runsByJob[job.Name],
		})
	}

	return result, nil
}

func (js *JobService) ListRuns(name string, limit int64) ([]RunView, error) {
	if js.cfg.JobByName(name) == nil {
		return nil, ErrJobNotFound
	}

	runs, err := js.Queries.GetRuns(context.Background(), sqlc.GetRunsParams{JobSlug: name, Limit: limit})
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
		endTime := ""
		var duration time.Duration
		if run.EndTime.Valid {
			endTime = formatTime(run.EndTime.Int64)
			duration = time.Duration(run.EndTime.Int64-run.StartTime) * time.Millisecond
		}

		result = append(result, RunView{
			ID:            run.ID,
			JobName:       run.JobName,
			StatusID:      run.StatusID,
			StartTime:     formatTime(run.StartTime),
			StartTimeUnix: run.StartTime,
			EndTime:       endTime,
			Duration:      duration.Truncate(time.Second).String(),
			Logs:          logsByRun[run.ID],
		})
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
	js.Events.SendJobEvent(false, js.getLatestRun(ctx, &run), nil)
	return &run, nil
}

func (js *JobService) endRun(ctx context.Context, run *sqlc.Run) {
	_, err := js.Queries.UpdateRun(ctx, sqlc.UpdateRunParams{
		StatusID: run.StatusID,
		EndTime:  sql.NullInt64{Int64: time.Now().UnixMilli(), Valid: true},
		ID:       run.ID,
	})
	if err != nil {
		slog.Error(err.Error())
		return
	}
	js.Events.SendJobEvent(js.CanStartRun(), js.getLatestRun(ctx, run), nil)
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
	js.Events.SendJobEvent(false, js.getLatestRun(ctx, run), nil)
}

func (js *JobService) getLatestRun(ctx context.Context, run *sqlc.Run) *RunView {
	runs, err := js.Queries.GetRuns(ctx, sqlc.GetRunsParams{JobSlug: run.JobSlug, Limit: 1})
	if err != nil {
		slog.Error(err.Error())
		return nil
	}
	if len(runs) == 0 {
		slog.Warn("No new run found")
		return nil
	}
	r := runs[0]
	logs, err := js.Queries.ListLogsByRunIDs(context.Background(), []int64{r.ID})
	if err != nil {
		slog.Error(err.Error())
		return nil
	}
	endTime := ""
	var duration time.Duration
	if r.EndTime.Valid {
		endTime = formatTime(r.EndTime.Int64)
		duration = time.Duration(r.EndTime.Int64-r.StartTime) * time.Millisecond
	}
	return &RunView{
		ID:            r.ID,
		JobName:       r.JobName,
		StatusID:      r.StatusID,
		StartTime:     formatTime(r.StartTime),
		StartTimeUnix: r.StartTime,
		EndTime:       endTime,
		Duration:      duration.Truncate(time.Second).String(),
		Logs:          logs,
	}
}
