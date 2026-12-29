package handlers

import (
	"context"
	"errors"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/flohoss/gocron/config"
	"github.com/flohoss/gocron/internal/jobs"
)

type JobLister interface {
	ListJobs() ([]jobs.JobView, error)
	ListRuns(name string, limit int64, before int64) ([]jobs.RunView, error)
}

type JobRunner interface {
	RunAllJobs() (bool, error)
	StartJob(name string) error
	ChangeJobs(states []config.JobState) error
}

type JobService interface {
	JobLister
	JobRunner
}

func NewJobHandler(js JobService) *JobHandler {
	return &JobHandler{
		jobs: js,
	}
}

type JobHandler struct {
	jobs JobService
}

func (jh *JobHandler) listJobsOperation() huma.Operation {
	return huma.Operation{
		OperationID: "get-jobs",
		Method:      http.MethodGet,
		Path:        "/api/jobs",
		Summary:     "Get jobs",
		Description: "Get jobs with run details but no logs.",
		Tags:        []string{"Jobs"},
	}
}

type Jobs struct {
	Body []jobs.JobView
}

func (jh *JobHandler) listJobsHandler(ctx context.Context, input *struct{}) (*Jobs, error) {
	jobViews, err := jh.jobs.ListJobs()
	if err != nil {
		return nil, huma.Error503ServiceUnavailable("Could not load jobs")
	}
	return &Jobs{Body: jobViews}, nil
}

func (jh *JobHandler) listRunsOperation() huma.Operation {
	return huma.Operation{
		OperationID: "get-runs",
		Method:      http.MethodGet,
		Path:        "/api/runs/{job_name}",
		Summary:     "Get runs",
		Description: "Get runs with logs for a job, optionally before a start time cursor.",
		Tags:        []string{"Runs"},
	}
}

type Runs struct {
	Body []jobs.RunView
}

func (jh *JobHandler) listRunsHandler(ctx context.Context, input *struct {
	Name   string `path:"job_name" minLength:"1" maxLength:"255" doc:"job name"`
	Limit  int64  `query:"limit" default:"5" doc:"number of runs to return"`
	Before int64  `query:"before" default:"0" doc:"only return runs started before this unix millisecond timestamp"`
}) (*Runs, error) {
	runViews, err := jh.jobs.ListRuns(input.Name, input.Limit, input.Before)
	if err != nil {
		if errors.Is(err, jobs.ErrJobNotFound) {
			return nil, huma.Error404NotFound("Job not found")
		}
		return nil, huma.Error500InternalServerError("Could not load runs")
	}
	return &Runs{Body: runViews}, nil
}

func (jh *JobHandler) executeJobsOperation() huma.Operation {
	return huma.Operation{
		OperationID: "post-jobs",
		Method:      http.MethodPost,
		Path:        "/api/jobs",
		Summary:     "Start jobs",
		Description: "Start all jobs in order of name.",
		Tags:        []string{"Jobs"},
	}
}

func (jh *JobHandler) executeJobsHandler(ctx context.Context, input *struct{}) (*struct{}, error) {
	if _, err := jh.jobs.RunAllJobs(); err != nil {
		return nil, huma.Error409Conflict(err.Error())
	}
	return nil, nil
}

func (jh *JobHandler) executeJobOperation() huma.Operation {
	return huma.Operation{
		OperationID: "post-job",
		Method:      http.MethodPost,
		Path:        "/api/jobs/{name}",
		Summary:     "Start job",
		Description: "Start single job.",
		Tags:        []string{"Jobs"},
	}
}

func (jh *JobHandler) executeJobHandler(ctx context.Context, input *struct {
	Name string `path:"name" maxLength:"255" doc:"job name"`
}) (*struct{}, error) {
	if err := jh.jobs.StartJob(input.Name); err != nil {
		if errors.Is(err, jobs.ErrJobNotFound) {
			return nil, huma.Error404NotFound("Job not found")
		}
		return nil, huma.Error500InternalServerError("Could not start job")
	}
	return nil, nil
}

func (jh *JobHandler) changeJobOperation() huma.Operation {
	return huma.Operation{
		OperationID: "put-job",
		Method:      http.MethodPut,
		Path:        "/api/jobs",
		Summary:     "Change jobs",
		Description: "Set the disabled state of the listed jobs.",
		Tags:        []string{"Jobs"},
	}
}

func (jh *JobHandler) changeJobHandler(ctx context.Context, input *struct {
	Body []config.JobState `minItems:"1" uniqueItems:"true" doc:"jobs to update"`
}) (*struct{}, error) {
	if err := jh.jobs.ChangeJobs(input.Body); err != nil {
		if errors.Is(err, jobs.ErrJobNotFound) {
			return nil, huma.Error404NotFound("Job not found")
		}
		return nil, huma.Error500InternalServerError("Could not change job")
	}
	return nil, nil
}
