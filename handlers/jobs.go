package handlers

import (
	"context"
	"errors"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"github.com/labstack/echo/v5"

	"github.com/flohoss/gocron/internal/jobs"
)

type JobService interface {
	GetHandler() echo.HandlerFunc
	ListJobs() ([]jobs.JobView, error)
	ListRuns(name string, limit int64) ([]jobs.RunView, error)
	RunAllJobs() (bool, error)
	StartJob(name string) error
	ChangeJob(action jobs.Action, name string) error
}

func NewJobHandler(js JobService) *JobHandler {
	return &JobHandler{
		JobService: js,
	}
}

type JobHandler struct {
	JobService JobService
}

func (jh *JobHandler) listJobsOperation() huma.Operation {
	return huma.Operation{
		OperationID: "get-jobs",
		Method:      http.MethodGet,
		Path:        "/api/jobs",
		Summary:     "Get jobs",
		Description: "Get jobs with run details but no logs.",
		Tags:        []string{"Jobs"},
		Security:    []map[string][]string{{sessionScheme: {}}},
	}
}

type Jobs struct {
	Body []jobs.JobView
}

func (jh *JobHandler) listJobsHandler(ctx context.Context, input *struct{}) (*Jobs, error) {
	jobViews, err := jh.JobService.ListJobs()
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
		Description: "Get runs with logs for a job.",
		Tags:        []string{"Runs"},
		Security:    []map[string][]string{{sessionScheme: {}}},
	}
}

type Runs struct {
	Body []jobs.RunView
}

func (jh *JobHandler) listRunsHandler(ctx context.Context, input *struct {
	Name  string `path:"job_name" minLength:"1" maxLength:"255" doc:"job name"`
	Limit int64  `query:"limit" default:"5" doc:"number of runs to return"`
}) (*Runs, error) {
	runViews, err := jh.JobService.ListRuns(input.Name, input.Limit)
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
		Security:    []map[string][]string{{sessionScheme: {}}},
	}
}

func (jh *JobHandler) executeJobsHandler(ctx context.Context, input *struct{}) (*struct{}, error) {
	if _, err := jh.JobService.RunAllJobs(); err != nil {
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
		Security:    []map[string][]string{{sessionScheme: {}}},
	}
}

func (jh *JobHandler) executeJobHandler(ctx context.Context, input *struct {
	Name string `path:"name" maxLength:"255" doc:"job name"`
}) (*struct{}, error) {
	if err := jh.JobService.StartJob(input.Name); err != nil {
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
		Summary:     "Change job",
		Description: "Change single job.",
		Tags:        []string{"Jobs"},
		Security:    []map[string][]string{{sessionScheme: {}}},
	}
}

func (jh *JobHandler) changeJobHandler(ctx context.Context, input *struct {
	Name   string      `query:"name" maxLength:"255" doc:"job name"`
	Action jobs.Action `query:"action" enum:"toggle,disable_all,enable_all,enable_scheduled,enable_non_scheduled" doc:"action to perform"`
}) (*struct{}, error) {
	if err := jh.JobService.ChangeJob(input.Action, input.Name); err != nil {
		if errors.Is(err, jobs.ErrJobNotFound) {
			return nil, huma.Error404NotFound("Job not found")
		}
		return nil, huma.Error500InternalServerError("Could not change job")
	}
	return nil, nil
}
