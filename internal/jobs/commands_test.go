package jobs

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/spf13/viper"

	"github.com/flohoss/gocron/config"
	"github.com/flohoss/gocron/internal/events"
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
			"printenv": {
				AllowAllArgs: true,
			},
		},
	}
	settings.Hydrate()
	return settings
}

func expansionTestSettings() config.TerminalSettings {
	settings := config.TerminalSettings{
		AllowAllCommands: false,
		AllowedCommands: map[string]config.AllowedCommands{
			"echo":     {AllowAllArgs: true},
			"printenv": {AllowAllArgs: true},
		},
	}
	settings.Hydrate()
	return settings
}

func TestExecute_EmptyCommandRejected(t *testing.T) {
	_, err := executeWithEnv("   ", testTerminalSettings(), nil)
	if err == nil {
		t.Fatal("expected error for empty command, got nil")
	}
	if err.Error() != "empty command" {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestExecute_DisallowedCommandRejected(t *testing.T) {
	_, err := executeWithEnv("whoami", testTerminalSettings(), nil)
	if err == nil {
		t.Fatal("expected error for disallowed command, got nil")
	}
	if !strings.Contains(err.Error(), `command "whoami" is not allowed`) {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestExecute_DisallowedArgumentRejected(t *testing.T) {
	_, err := executeWithEnv("docker images", testTerminalSettings(), nil)
	if err == nil {
		t.Fatal("expected error for disallowed argument, got nil")
	}
	if !strings.Contains(err.Error(), `argument "images" is not allowed for command "docker"`) {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestExecute_CommandWithNoArgsRejectedWhenArgsProvided(t *testing.T) {
	_, err := executeWithEnv("echo hello", testTerminalSettings(), nil)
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

	out, err := executeWithEnv("echo hello", settings, nil)
	if err != nil {
		t.Fatalf("expected command to succeed, got error: %v", err)
	}
	if !strings.Contains(out, "hello") {
		t.Fatalf("unexpected output: %q", out)
	}
}

func loadEnvTestJob(t *testing.T) *config.Store {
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
	v.Set("terminal.allowed_commands", map[string]any{
		"echo":     map[string]any{"allow_all_args": true},
		"printenv": map[string]any{"allow_all_args": true},
	})
	cfg := config.NewStore("")
	if err := cfg.Load(v); err != nil {
		t.Fatalf("failed to load test config: %v", err)
	}
	return cfg
}

func TestJobEnvironment_ExpandsOrderAndLeavesProcessEnv(t *testing.T) {
	cfg := loadEnvTestJob(t)
	job := cfg.JobByName("env-execute-job")
	if job == nil {
		t.Fatal("expected test job to exist")
	}

	t.Setenv("EXISTING_VAR", "original")

	env := jobEnvironment(cfg.EnvsForJob(job))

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
	cfg := loadEnvTestJob(t)

	t.Setenv("EXECUTE_TEST_VALUE", "process-value")

	e := events.New(nil)
	cs := NewCommandService(cfg, e)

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
	cfg := loadEnvTestJob(t)

	e := events.New(nil)
	cs := NewCommandService(cfg, e)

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
	t.Setenv("EMPTY_VALUE", "")

	env := []string{
		"FROM_JOB=job-value",
		"OVERRIDE=job-first",
		"OVERRIDE=job-last",
	}
	lookup := environLookup(env)
	if value, ok := lookup("FROM_JOB"); !ok || value != "job-value" {
		t.Fatalf("expected job env value, got %q ok=%v", value, ok)
	}
	if value, _ := lookup("OVERRIDE"); value != "job-last" {
		t.Fatalf("expected last job env entry to win, got %q", value)
	}
	if value, ok := lookup("FROM_PROCESS"); !ok || value != "process-value" {
		t.Fatalf("expected process env fallback, got %q ok=%v", value, ok)
	}
	if _, ok := lookup("MISSING"); ok {
		t.Fatal("expected unknown key to report missing")
	}
	if value, ok := lookup("EMPTY_VALUE"); !ok || value != "" {
		t.Fatalf("expected set-but-empty variable to report found, got %q ok=%v", value, ok)
	}

	processLookup := environLookup(nil)
	if value, ok := processLookup("OVERRIDE"); !ok || value != "process-value" {
		t.Fatalf("expected nil env to fall back to process env, got %q ok=%v", value, ok)
	}
}

func TestExecuteWithEnv_ExpandsJobEnvInArgs(t *testing.T) {
	settings := expansionTestSettings()
	env := jobEnvironment(config.OrderedEnvs{
		Order: []string{"REPO", "TARGET"},
		Data:  map[string]string{"REPO": "pcloud", "TARGET": "${REPO}/home-assistant"},
	})

	out, err := executeWithEnv(`printenv REPO`, settings, env)
	if err != nil {
		t.Fatalf("expected success, got %v", err)
	}
	if got := strings.TrimSpace(out); got != "pcloud" {
		t.Fatalf("expected child to see REPO=pcloud, got %q", got)
	}

	out, err = executeWithEnv(`echo ${REPO}:$REPO`, settings, env)
	if err != nil {
		t.Fatalf("expected success, got %v", err)
	}
	if got := strings.TrimSpace(out); got != "pcloud:pcloud" {
		t.Fatalf("expected both ${REPO} and $REPO to expand against the job env, got %q", got)
	}

	out, err = executeWithEnv(`echo ${TARGET}`, settings, env)
	if err != nil {
		t.Fatalf("expected success, got %v", err)
	}
	if got := strings.TrimSpace(out); got != "pcloud/home-assistant" {
		t.Fatalf("expected nested expansion target=${REPO}/home-assistant to resolve transitively like a job run, got %q", got)
	}
}

func TestExecuteWithEnv_ExpandsProcessEnvWithoutJobEnv(t *testing.T) {
	t.Setenv("TERMINAL_EXPAND_VAR", "from-process")

	out, err := executeWithEnv("echo ${TERMINAL_EXPAND_VAR}", expansionTestSettings(), nil)
	if err != nil {
		t.Fatalf("expected success, got %v", err)
	}
	if got := strings.TrimSpace(out); got != "from-process" {
		t.Fatalf("expected process env expansion in plain terminal, got %q", got)
	}
}

func TestExecuteWithEnv_JobEnvOverridesProcessForExpansion(t *testing.T) {
	t.Setenv("TERMINAL_OVERRIDE_VAR", "process-value")

	out, err := executeWithEnv("echo ${TERMINAL_OVERRIDE_VAR}", expansionTestSettings(), []string{"TERMINAL_OVERRIDE_VAR=job-value"})
	if err != nil {
		t.Fatalf("expected success, got %v", err)
	}
	if got := strings.TrimSpace(out); got != "job-value" {
		t.Fatalf("expected job env value to win over process env, got %q", got)
	}
}

func TestExecuteWithEnv_MissingVarExpandsToEmpty(t *testing.T) {
	out, err := executeWithEnv("echo pre=${GOCRON_TERMINAL_MISSING_VAR}post", expansionTestSettings(), nil)
	if err != nil {
		t.Fatalf("expected success, got %v", err)
	}
	if got := strings.TrimSpace(out); got != "pre=post" {
		t.Fatalf("expected unset variable to expand to empty string, got %q", got)
	}
}

func TestExecuteWithEnv_ExpansionRunsBeforeAllowlistValidation(t *testing.T) {
	settings := config.TerminalSettings{
		AllowAllCommands: false,
		AllowedCommands: map[string]config.AllowedCommands{
			"echo": {Args: []string{"allowed"}},
		},
	}
	settings.Hydrate()

	if _, err := executeWithEnv("echo ${EXPANDED_ARG}", settings, []string{"EXPANDED_ARG=allowed"}); err != nil {
		t.Fatalf("expected expanded argument to pass the allowlist, got %v", err)
	}

	_, err := executeWithEnv("echo ${EXPANDED_ARG}", settings, []string{"EXPANDED_ARG=forbidden"})
	if err == nil {
		t.Fatal("expected disallowed expanded argument to be rejected")
	}
	if !strings.Contains(err.Error(), `argument "forbidden" is not allowed for command "echo"`) {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestExecuteWithEnv_AllowlistChecksExpandedCommandName(t *testing.T) {
	// EXPANSION_CMD expands to printenv, and the allowlist decides after
	// expansion, so the command position cannot escape the allowlist.
	settings := config.TerminalSettings{
		AllowAllCommands: false,
		AllowedCommands: map[string]config.AllowedCommands{
			"echo": {AllowAllArgs: true},
		},
	}
	settings.Hydrate()

	env := []string{"EXPANSION_CMD=printenv", "REPO=pcloud"}

	out, err := executeWithEnv(`$EXPANSION_CMD REPO`, expansionTestSettings(), env)
	if err != nil {
		t.Fatalf("expected allowed command name after expansion, got %v", err)
	}
	if got := strings.TrimSpace(out); got != "pcloud" {
		t.Fatalf("expected printenv via expanded command name, got %q", got)
	}

	_, err = executeWithEnv("$EXPANSION_CMD REPO", settings, env)
	if err == nil {
		t.Fatal("expected expanded command name to be validated against the allowlist")
	}
	if !strings.Contains(err.Error(), `command "printenv" is not allowed`) {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestExecuteWithEnv_LiteralDollarIsPreserved(t *testing.T) {
	out, err := executeWithEnv("echo 100$ end", expansionTestSettings(), nil)
	if err != nil {
		t.Fatalf("expected success, got %v", err)
	}
	if got := strings.TrimSpace(out); got != "100$ end" {
		t.Fatalf("expected a trailing dollar without a name to stay literal, got %q", got)
	}
}

func TestTokenizeCommand(t *testing.T) {
	tests := []struct {
		input string
		want  []string
	}{
		{input: "echo hello", want: []string{"echo", "hello"}},
		{input: "echo   lots   of   spaces  ", want: []string{"echo", "lots", "of", "spaces"}},
		{input: `echo "quoted text"`, want: []string{"echo", "quoted text"}},
		{input: `echo 'single words' "double words"`, want: []string{"echo", "single words", "double words"}},
		{input: `sh -c 'echo "hello world" | grep world'`, want: []string{"sh", "-c", `echo "hello world" | grep world`}},
		{input: `echo mixed'quote in'word`, want: []string{"echo", "mixedquote inword"}},
		{input: `echo it\ has\ spaces`, want: []string{"echo", "it has spaces"}},
		{input: "echo\ttab\ttoken", want: []string{"echo", "tab", "token"}},
		{input: `echo '$A' "$A" $A`, want: []string{"echo", "$A", "valA", "valA"}},
		{input: `echo '$A'$B $A"B" \$A$B`, want: []string{"echo", "$AvalB", "valAB", "$AvalB"}},
		{input: `echo "\"x\""`, want: []string{"echo", `"x"`}},
	}

	env := []string{"A=valA", "B=valB"}
	for _, tt := range tests {
		got, err := tokenizeCommand(tt.input, env)
		if err != nil {
			t.Errorf("tokenizeCommand(%q): unexpected error %v", tt.input, err)
			continue
		}
		if strings.Join(got, "\x00") != strings.Join(tt.want, "\x00") {
			t.Errorf("tokenizeCommand(%q) = %q, want %q", tt.input, got, tt.want)
		}
	}
}

func TestTokenizeCommand_UnterminatedQuoteRejected(t *testing.T) {
	for _, input := range []string{`echo "unterminated`, `echo 'unterminated`, `echo ok "then bad`} {
		_, err := tokenizeCommand(input, nil)
		if err == nil {
			t.Errorf("tokenizeCommand(%q): expected unterminated quote error, got nil", input)
			continue
		}
		if !strings.Contains(err.Error(), "unterminated quote") {
			t.Errorf("tokenizeCommand(%q): unexpected error %v", input, err)
		}
	}
}

func TestExecuteWithEnv_EscapedDollarStaysLiteral(t *testing.T) {
	env := []string{"EXECUTE_TEST_VALUE=from-env"}
	out, err := executeWithEnv(`echo \$EXECUTE_TEST_VALUE $EXECUTE_TEST_VALUE\$`, expansionTestSettings(), env)
	if err != nil {
		t.Fatalf("expected success, got %v", err)
	}
	if got := strings.TrimSpace(out); got != "$EXECUTE_TEST_VALUE from-env$" {
		t.Fatalf("expected escaped dollar to stay literal, got %q", got)
	}
}

func TestExecuteWithEnv_CommandSubstitutionRejected(t *testing.T) {
	for _, cmd := range []string{"echo $(echo hi)", "echo `echo hi`"} {
		_, err := executeWithEnv(cmd, expansionTestSettings(), nil)
		if err == nil {
			t.Fatalf("executeWithEnv(%q): expected error, got nil", cmd)
		}
		if !strings.Contains(err.Error(), "unexpected command substitution") {
			t.Fatalf("executeWithEnv(%q): unexpected error %v", cmd, err)
		}
	}
}

func TestExecuteWithEnv_QuotedArgsReachCommandAsSingleArg(t *testing.T) {
	settings := config.TerminalSettings{
		AllowAllCommands: false,
		AllowedCommands: map[string]config.AllowedCommands{
			"sh": {AllowAllArgs: true},
		},
	}
	settings.Hydrate()

	out, err := executeWithEnv(`sh -c 'printf "[%s]" "$1"' sh "hello world"`, settings, nil)
	if err != nil {
		t.Fatalf("expected success, got %v", err)
	}
	if got := strings.TrimSpace(out); got != "[hello world]" {
		t.Fatalf("expected quoted argument to stay one argument, got %q", got)
	}
}

func TestExecuteWithEnv_SingleQuotedScriptPassesThroughUnexpanded(t *testing.T) {
	settings := config.TerminalSettings{
		AllowAllCommands: false,
		AllowedCommands: map[string]config.AllowedCommands{
			"sh": {AllowAllArgs: true},
		},
	}
	settings.Hydrate()

	// $1 is a positional parameter inside the child shell script; the
	// terminal must not expand or delete it before the shell sees it.
	env := []string{"EXECUTE_TEST_VALUE=from-env"}
	out, err := executeWithEnv(`sh -c 'printf "[%s]" "$1"' sh "$EXECUTE_TEST_VALUE"`, settings, env)
	if err != nil {
		t.Fatalf("expected success, got %v", err)
	}
	if got := strings.TrimSpace(out); got != "[from-env]" {
		t.Fatalf("expected positionals preserved and outer var expanded, got %q", got)
	}
}

func TestExecuteWithEnv_ShellPathUnchangedWithAllowAllCommands(t *testing.T) {
	settings := config.TerminalSettings{AllowAllCommands: true}
	env := []string{"SHELL_EXPAND_VAR=shell-expanded"}

	out, err := executeWithEnv(`echo ${SHELL_EXPAND_VAR}-by-shell`, settings, env)
	if err != nil {
		t.Fatalf("expected success, got %v", err)
	}
	// The shell expands the variable itself; gocron must not pre-expand it.
	if got := strings.TrimSpace(out); got != "shell-expanded-by-shell" {
		t.Fatalf("expected shell to expand the variable without pre-expansion, got %q", got)
	}
}

func TestExecuteWithEnv_PlainTerminalPrintenvStaysLiteralForChild(t *testing.T) {
	// printenv takes a variable name, not a value, so the name must survive
	// literally; expansion applies to the value the child resolves.
	t.Setenv("PLAIN_TERMINAL_VAR", "plain-value")

	out, err := executeWithEnv("printenv PLAIN_TERMINAL_VAR", expansionTestSettings(), nil)
	if err != nil {
		t.Fatalf("expected success, got %v", err)
	}
	if got := strings.TrimSpace(out); got != "plain-value" {
		t.Fatalf("expected printenv to read the plain value from process env, got %q", got)
	}
}

func TestExecuteCommand_ExpandsJobEnvInAllowlistMode(t *testing.T) {
	cfg := loadEnvTestJob(t)

	e := events.New(nil)
	cs := NewCommandService(cfg, e)

	commandEvents, stopSubscribe := events.SubscribeCommand(e)
	defer stopSubscribe()

	done := make(chan struct{})
	go func() {
		cs.ExecuteCommand(`echo value="${EXECUTE_TEST_VALUE}"`, "env-execute-job")
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("ExecuteCommand did not return in time")
	}

	deadline := time.Now().Add(2 * time.Second)
	var loggedRawCommand, loggedExpandedOutput bool
	for !loggedRawCommand || !loggedExpandedOutput {
		select {
		case payload := <-commandEvents:
			var info events.CommandInfo
			if err := json.Unmarshal(payload, &info); err != nil {
				t.Fatalf("failed to parse command event: %v", err)
			}
			if info.Severity == int(Debug) && info.Command == `Executing command: echo value="${EXECUTE_TEST_VALUE}" (job: Env Execute Job)` {
				loggedRawCommand = true
			}
			if info.Severity == int(Info) && strings.Contains(info.Command, "value=from-env") {
				loggedExpandedOutput = true
			}
		default:
		}
		if time.Now().After(deadline) {
			t.Fatalf("expected raw command log and expanded output, got raw=%v expanded=%v", loggedRawCommand, loggedExpandedOutput)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestExecuteCommand_RejectsDisallowedCommandWithJobEnv(t *testing.T) {
	cfg := loadEnvTestJob(t)

	e := events.New(nil)
	cs := NewCommandService(cfg, e)

	commandEvents, stopSubscribe := events.SubscribeCommand(e)
	defer stopSubscribe()

	done := make(chan struct{})
	go func() {
		cs.ExecuteCommand("cat /etc/hostname", "env-execute-job")
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("ExecuteCommand did not return in time")
	}

	deadline := time.Now().Add(2 * time.Second)
	var errorSeen bool
	for {
		select {
		case payload := <-commandEvents:
			var info events.CommandInfo
			if err := json.Unmarshal(payload, &info); err != nil {
				t.Fatalf("failed to parse command event: %v", err)
			}
			if info.Severity == int(Error) && strings.Contains(info.Command, `command "cat" is not allowed`) {
				errorSeen = true
			}
		default:
		}
		if errorSeen {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("expected an error event for the disallowed command when a job env is selected")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
