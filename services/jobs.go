package services

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
	_ "github.com/glebarez/go-sqlite"
	"github.com/labstack/echo/v5"
	"github.com/spf13/viper"

	"github.com/flohoss/gocron/config"
	"github.com/flohoss/gocron/internal/commands"
	"github.com/flohoss/gocron/internal/events"
	"github.com/flohoss/gocron/internal/healthcheck"
	"github.com/flohoss/gocron/internal/scheduler"
	"github.com/flohoss/gocron/services/jobs"
)

const (
	DATE_FORMAT = "2006-01-02 15:04:05"
)

var ErrRunActive = errors.New("a run is already active")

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
	Logs          []jobs.ListLogsByRunIDsRow `json:"logs"`
}

func NewJobService() (*JobService, error) {
	db, err := setupSQLite()
	if err != nil {
		slog.Error(err.Error())
		os.Exit(1)
	}

	queries := jobs.New(db)

	ctx, cancel := context.WithCancel(context.Background())
	js := &JobService{DB: db, Queries: queries, jobCtx: ctx, jobCancel: cancel}
	queries.StopRunning(context.Background())
	js.setupJobs()
	js.setupViperWatcher()

	return js, nil
}

func (js *JobService) setupJobs() {
	// stop any previous running scheduler without waiting for in-flight jobs
	if js.Scheduler != nil {
		_ = js.Scheduler.Stop()
	}

	js.Scheduler = scheduler.New(config.GetLocation())
	var cronJobs = config.GetAllCrons()
	for sTime := range cronJobs {
		if err := js.Scheduler.Add(sTime, func() {
			_, _ = js.ExecuteJobs(cronJobs[sTime])
		}); err != nil {
			slog.Error("Failed to schedule job, skipping", "cron", sTime, "error", err)
		}
	}

	if config.GetDeleteRunsAfterDays() > 0 {
		if err := js.Scheduler.Add("0 0 * * *", func() {
			js.Queries.DeleteOldRuns(context.Background(), time.Now().AddDate(0, 0, -int(config.GetDeleteRunsAfterDays())).UnixMilli())
		}); err != nil {
			slog.Error("Failed to schedule run cleanup", "error", err)
		}
	}
	// delete any orphaned runs inside the db for cleanup
	deleteOrphanedRuns(js.Queries)
}

func (js *JobService) setupViperWatcher() {
	var (
		mu    sync.Mutex
		timer *time.Timer
	)

	debounce := func(d time.Duration, fn func()) {
		mu.Lock()
		defer mu.Unlock()

		if timer != nil {
			timer.Stop()
		}
		timer = time.AfterFunc(d, fn)
	}

	viper.OnConfigChange(func(e fsnotify.Event) {
		debounce(2*time.Second, func() {
			if err := config.ValidateAndLoadConfig(viper.GetViper()); err != nil {
				slog.Error("Failed to reload configuration, keeping old settings", "error", err)
				return
			}

			js.setupJobs()
			js.Events.SendJobEvent(js.CanStartRun(), nil, js.ListJobs())

			slog.Info("Configuration reloaded",
				"jobs", len(config.GetJobs()),
				"schedules", len(config.GetAllCrons()),
			)
		})
	})

	viper.WatchConfig()
}

type JobService struct {
	DB         *sql.DB
	Queries    *jobs.Queries
	Scheduler  *scheduler.Scheduler
	Events     *events.Event
	jobCtx     context.Context
	jobCancel  context.CancelFunc
	jobMu      sync.Mutex
	jobRunning bool
}

func (js *JobService) SetEvents(e *events.Event) {
	js.Events = e
}

func (js *JobService) GetQueries() *jobs.Queries {
	return js.Queries
}

func (js *JobService) GetDB() *sql.DB {
	return js.DB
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

func deleteOrphanedRuns(queries *jobs.Queries) {
	slugs := []string{}
	for _, job := range config.GetJobs() {
		slugs = append(slugs, job.Slug)
	}
	queries.DeleteObsoleteRuns(context.Background(), slugs)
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
		jobs = config.GetJobs()
	}

	healthcheck.SendStart()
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
		healthcheck.SendEnd()
	}
	return succeeded, nil
}

func (js *JobService) ExecuteJob(job *config.Job) bool {
	healthcheck.SendStart()
	succeeded := js.runJob(job)
	if succeeded {
		healthcheck.SendEnd()
	}
	return succeeded
}

func (js *JobService) runJob(job *config.Job) bool {
	ctx := js.jobCtx

	run, err := js.startRun(ctx, job.Name, job.Slug)
	if err != nil {
		slog.Error(err.Error())
		healthcheck.SendFailure()
		return false
	}

	envs := config.GetEnvsForJob(job)
	env := jobEnviron(envs)

	js.writeLog(ctx, run, Debug, envKeysMessage(envs.Order))

	succeeded := true
	timeout := config.GetTimeoutForJob(job)
	retries := config.GetRetriesForJob(job)
	for _, command := range config.GetCommandsForJob(job) {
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
			healthcheck.SendFailure()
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

func jobEnviron(envs config.OrderedEnvs) []string {
	values := make(map[string]string, len(envs.Order))
	lookup := func(key string) string {
		if value, ok := values[key]; ok {
			return value
		}
		return os.Getenv(key)
	}
	env := os.Environ()
	for _, key := range envs.Order {
		values[key] = os.Expand(envs.Data[key], lookup)
		env = append(env, key+"="+values[key])
	}
	return env
}

func (js *JobService) ListJobs() []JobView {
	jobs := config.GetJobs()

	runs, err := js.Queries.GetThreeRunsPerJobName(context.Background())
	if err != nil {
		slog.Error(err.Error())
		return []JobView{}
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
				Cron:        config.GetJobsCron(&job),
				DisableCron: job.DisableCron,
				Disabled:    job.Disabled,
			},
			Runs: runsByJob[job.Name],
		})
	}

	return result
}

func (js *JobService) ListRuns(name string, limit int64) ([]RunView, error) {
	runs, err := js.Queries.GetRuns(context.Background(), jobs.GetRunsParams{JobSlug: name, Limit: limit})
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

	logsByRun := make(map[int64][]jobs.ListLogsByRunIDsRow)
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

func (js *JobService) startRun(ctx context.Context, jobName string, jobSlug string) (*jobs.Run, error) {
	run, err := js.Queries.CreateRun(ctx, jobs.CreateRunParams{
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

func (js *JobService) endRun(ctx context.Context, run *jobs.Run) {
	_, err := js.Queries.UpdateRun(ctx, jobs.UpdateRunParams{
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

func (js *JobService) writeLog(ctx context.Context, run *jobs.Run, severity Severity, message string) {
	_, err := js.Queries.CreateLog(ctx, jobs.CreateLogParams{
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

func (js *JobService) getLatestRun(ctx context.Context, run *jobs.Run) *RunView {
	runs, err := js.Queries.GetRuns(ctx, jobs.GetRunsParams{JobSlug: run.JobSlug, Limit: 1})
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
