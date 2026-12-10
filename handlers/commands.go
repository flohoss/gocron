package handlers

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"github.com/flohoss/gocron/config"
	"github.com/flohoss/gosso/v3"
)

type CommandsService interface {
	ExecuteCommand(cmdString, jobSlug string)
}

func NewCommandHandler(cs CommandsService) *CommandHandler {
	return &CommandHandler{
		CommandsService: cs,
	}
}

type CommandHandler struct {
	CommandsService CommandsService
}

func (ch *CommandHandler) executeCommandOperation() huma.Operation {
	return huma.Operation{
		OperationID: "post-command",
		Method:      http.MethodPost,
		Path:        "/api/command",
		Summary:     "Execute command",
		Description: "Execute command, optionally with the environment of a job.",
		Tags:        []string{"Command"},
		Security:    []map[string][]string{{gosso.SecurityScheme: {}}},
	}
}

func (ch *CommandHandler) executeCommandHandler(ctx context.Context, input *struct {
	RawBody huma.MultipartFormFiles[struct {
		Command string `form:"command" minLength:"1" maxLength:"255" doc:"command to execute"`
		JobSlug string `form:"job_slug" maxLength:"255" required:"false" doc:"job slug, optional, executes the command with the job's environment"`
	}]
}) (*struct{}, error) {
	jobSlug := input.RawBody.Data().JobSlug
	if jobSlug != "" && config.GetJobByName(jobSlug) == nil {
		return nil, huma.Error400BadRequest("Job not found")
	}
	go ch.CommandsService.ExecuteCommand(input.RawBody.Data().Command, jobSlug)
	return nil, nil
}
