package services

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/flohoss/gocron/config"
	"github.com/flohoss/gocron/internal/commands"
	"github.com/flohoss/gocron/internal/events"
)

type CommandsService struct {
	Events *events.Event
}

func NewCommandService(e *events.Event) *CommandsService {
	return &CommandsService{
		Events: e,
	}
}

func (cs *CommandsService) ExecuteCommand(cmdString, jobSlug string) {
	if jobSlug == "" {
		cs.Events.SendCommandEvent(int(Debug), fmt.Sprintf("Executing command: %s", cmdString))
		out, err := execute(cmdString, config.GetTerminalSettings())
		if err != nil {
			cs.Events.SendCommandEvent(int(Error), fmt.Sprintf("Error executing command: %s, %s", cmdString, err.Error()))
		}
		cs.Events.SendCommandEvent(int(Info), out)
		return
	}

	job := config.GetJobByName(jobSlug)
	if job == nil {
		cs.Events.SendCommandEvent(int(Error), fmt.Sprintf("Error executing command: job %q not found", jobSlug))
		return
	}

	envs := config.GetEnvsForJob(job)

	cs.Events.SendCommandEvent(int(Debug), envKeysMessage(envs.Order))
	cs.Events.SendCommandEvent(int(Debug), fmt.Sprintf("Executing command %q with job %s", cmdString, job.Name))
	out, err := executeWithEnv(cmdString, config.GetTerminalSettings(), jobEnvironment(envs))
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

	parts, quotedSingle, err := tokenizeCommand(cmdString)
	if err != nil {
		return "", err
	}
	lookup := environLookup(env)
	for i, part := range parts {
		if quotedSingle[i] {
			continue
		}
		parts[i] = os.Expand(part, expansionLookup(lookup))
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

func tokenizeCommand(cmdString string) ([]string, []bool, error) {
	var parts []string
	var quotedSingle []bool
	var current strings.Builder
	started := false
	quote := rune(0)
	singleQuoted := false

	flush := func() {
		if !started {
			return
		}
		parts = append(parts, current.String())
		quotedSingle = append(quotedSingle, singleQuoted)
		current.Reset()
		started = false
		singleQuoted = false
	}

	runes := []rune(cmdString)
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				current.WriteRune(r)
			}
		case r == '"' || r == '\'':
			quote = r
			singleQuoted = singleQuoted || r == '\''
			started = true
		case r == ' ' || r == '\t' || r == '\n' || r == '\r':
			flush()
		case r == '\\' && i+1 < len(runes):
			current.WriteRune(runes[i+1])
			started = true
			i++
		default:
			current.WriteRune(r)
			started = true
		}
	}
	flush()

	if quote != 0 {
		return nil, nil, fmt.Errorf("unterminated quote in command")
	}
	if len(parts) == 0 {
		return nil, nil, errors.New("empty command")
	}
	return parts, quotedSingle, nil
}
