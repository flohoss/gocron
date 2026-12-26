package jobs

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"mvdan.cc/sh/v3/expand"
	"mvdan.cc/sh/v3/syntax"

	"github.com/flohoss/gocron/config"
	"github.com/flohoss/gocron/internal/commands"
	"github.com/flohoss/gocron/internal/events"
)

type CommandsService struct {
	cfg    *config.Store
	Events *events.Event
}

func NewCommandService(cfg *config.Store, e *events.Event) *CommandsService {
	return &CommandsService{
		cfg:    cfg,
		Events: e,
	}
}

func (cs *CommandsService) ExecuteCommand(cmdString, jobSlug string) error {
	var job *config.Job
	if jobSlug != "" {
		job = cs.cfg.JobByName(jobSlug)
		if job == nil {
			return ErrJobNotFound
		}
	}

	go cs.execute(cmdString, job)
	return nil
}

func (cs *CommandsService) execute(cmdString string, job *config.Job) {
	settings := cs.cfg.TerminalSettings()
	if job == nil {
		cs.Events.SendCommandEvent(int(Debug), fmt.Sprintf("Executing command: %s", cmdString))
		out, err := execute(cmdString, settings)
		if err != nil {
			cs.Events.SendCommandEvent(int(Error), fmt.Sprintf("Error executing command: %s, %s", cmdString, err.Error()))
		}
		cs.Events.SendCommandEvent(int(Info), out)
		return
	}

	envs := cs.cfg.EnvsForJob(job)
	cs.Events.SendCommandEvent(int(Debug), envKeysMessage(envs.Order))
	cs.Events.SendCommandEvent(int(Debug), fmt.Sprintf("Executing command %q with job %s", cmdString, job.Name))
	out, err := executeWithEnv(cmdString, settings, jobEnvironment(envs))
	if err != nil {
		cs.Events.SendCommandEvent(int(Error), fmt.Sprintf("Error executing command: %s, %s", cmdString, err.Error()))
	}
	cs.Events.SendCommandEvent(int(Info), out)
}

func execute(cmdString string, settings config.TerminalSettings) (string, error) {
	return executeWithEnv(cmdString, settings, nil)
}

func executeWithEnv(cmdString string, settings config.TerminalSettings, env []string) (string, error) {
	if settings.AllowAllCommands {
		return commands.ExecuteCommandWithEnv(context.Background(), cmdString, 0, env)
	}

	parts, err := tokenizeCommand(cmdString, env)
	if err != nil {
		return "", err
	}

	cmdName := parts[0]
	args := parts[1:]

	cmdConfig, found := settings.AllowedCommands[cmdName]
	if !found {
		return "", fmt.Errorf("command %q is not allowed", cmdName)
	}

	if len(cmdConfig.Args) > 0 {
		if len(args) > 0 {
			for _, arg := range args {
				if _, found := cmdConfig.AllowedArgsMap[arg]; !found {
					return "", fmt.Errorf("argument %q is not allowed for command %q", arg, cmdName)
				}
			}
		}
	} else if len(args) > 0 && !cmdConfig.AllowAllArgs {
		return "", fmt.Errorf("command %q does not allow any arguments", cmdName)
	}

	cmd := exec.Command(cmdName, args...)
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	if err != nil {
		return string(out), err
	}
	if len(out) == 0 {
		return "No output", nil
	}
	return string(out), nil
}

func tokenizeCommand(cmdString string, env []string) ([]string, error) {
	parser := syntax.NewParser(syntax.Variant(syntax.LangPOSIX))
	var words []*syntax.Word
	if err := parser.Words(strings.NewReader(cmdString), func(word *syntax.Word) bool {
		words = append(words, word)
		return true
	}); err != nil {
		var parseErr syntax.ParseError
		if errors.As(err, &parseErr) && strings.Contains(parseErr.Text, "without closing quote") {
			return nil, errors.New("unterminated quote in command")
		}
		return nil, fmt.Errorf("invalid command: %w", err)
	}
	if len(words) == 0 {
		return nil, errors.New("empty command")
	}

	cfg := &expand.Config{Env: expand.ListEnviron(append(os.Environ(), env...)...)}
	parts := make([]string, 0, len(words))
	for _, word := range words {
		part, err := expand.Literal(cfg, word)
		if err != nil {
			return nil, err
		}
		parts = append(parts, part)
	}
	return parts, nil
}
