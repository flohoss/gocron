package config

import (
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/spf13/viper"
)

func ptr[T any](v T) *T {
	return &v
}

var testStore *Store

func setConfigForTest(t *testing.T, testCfg Config) *Store {
	t.Helper()

	s := &Store{filePath: DefaultConfigFile, cfg: testCfg}
	previous := testStore
	testStore = s
	t.Cleanup(func() { testStore = previous })
	return s
}

func loadTestConfig(v *viper.Viper) error {
	s := NewStore("")
	if err := s.Load(v); err != nil {
		return err
	}
	testStore = s
	return nil
}

func TestNewStore_UsesDefaultWhenEmpty(t *testing.T) {
	expected := filepath.Clean(DefaultConfigFile)
	if got := NewStore("").File(); got != expected {
		t.Fatalf("unexpected default config file path: got %q want %q", got, expected)
	}
}

func TestTerminalSettingsHydrate_PopulatesAllowedArgsMap(t *testing.T) {
	settings := TerminalSettings{
		AllowedCommands: map[string]AllowedCommands{
			"docker": {
				Args: []string{"ps", "version"},
			},
		},
	}

	settings.Hydrate()

	docker := settings.AllowedCommands["docker"]
	if docker.AllowedArgsMap == nil {
		t.Fatal("expected allowed args map to be initialized")
	}
	if _, ok := docker.AllowedArgsMap["ps"]; !ok {
		t.Fatal("expected argument ps to be present in allowed args map")
	}
	if _, ok := docker.AllowedArgsMap["version"]; !ok {
		t.Fatal("expected argument version to be present in allowed args map")
	}
}

func TestSetJobStates(t *testing.T) {
	setConfigForTest(t, Config{
		Jobs: []Job{
			{Name: "job-a", Slug: "job-a", Disabled: false},
			{Name: "Job B [special]", Slug: "job-b-special", Disabled: true},
			{Name: "job-c", Slug: "job-c", Disabled: false},
		},
	})

	err := testStore.SetJobStates([]JobState{
		{Name: "job-a", Disabled: true},
		{Name: "Job B [special]", Disabled: false},
	})
	if err != nil {
		t.Fatalf("expected no error updating existing jobs, got: %v", err)
	}
	jobs := testStore.Jobs()
	if !jobs[0].Disabled {
		t.Fatal("expected job-a to be disabled")
	}
	if jobs[1].Disabled {
		t.Fatal("expected Job B [special] to be enabled")
	}
	if jobs[2].Disabled {
		t.Fatal("expected job-c to remain unchanged")
	}

	if err := testStore.SetJobStates([]JobState{{Name: "job-c", Disabled: true}, {Name: "missing", Disabled: true}}); err == nil {
		t.Fatal("expected error updating missing job")
	}
	if testStore.Jobs()[2].Disabled {
		t.Fatal("expected job-c to remain unchanged when another name is missing")
	}

	if err := testStore.SetJobStates([]JobState{{Name: "job-a", Disabled: false}, {Name: "JOB-A", Disabled: true}}); err != nil {
		t.Fatalf("expected no error updating a job by name and slug, got: %v", err)
	}
	if !testStore.Jobs()[0].Disabled {
		t.Fatal("expected the last state to win when name and slug match the same job")
	}
}

func TestGetEnvsForJob_MergesDefaultsAndOverrides(t *testing.T) {
	setConfigForTest(t, Config{
		JobDefaults: JobDefaults{
			Envs: []Env{{Key: "A", Value: "1"}, {Key: "B", Value: "2"}},
		},
		Jobs: []Job{{
			Name: "job-1",
			Envs: []Env{{Key: "B", Value: "3"}, {Key: "C", Value: "4"}},
		}},
	})

	job := Job{
		Name: "job-1",
		Envs: []Env{{Key: "B", Value: "3"}, {Key: "C", Value: "4"}},
	}
	envs := testStore.EnvsForJob(&job)

	expectedOrder := []string{"A", "B", "C"}
	if !reflect.DeepEqual(envs.Order, expectedOrder) {
		t.Fatalf("unexpected env order: got %#v want %#v", envs.Order, expectedOrder)
	}
	if envs.Data["A"] != "1" || envs.Data["B"] != "3" || envs.Data["C"] != "4" {
		t.Fatalf("unexpected env data: %#v", envs.Data)
	}
}

func TestEnvKeyValidation_KeepsValueExpansionWorking(t *testing.T) {
	t.Setenv("GOCRON_REGRESSION_HOME", "/srv/backups")
	t.Setenv("GOCRON_REGRESSION_RETENTION", "7")

	v := baseConfig()
	v.Set("jobs", []map[string]any{{
		"name":     "Env Expansion Job",
		"commands": []string{"echo test"},
		"envs": []map[string]string{
			{"key": "BACKUP_DIR", "value": "${GOCRON_REGRESSION_HOME}/nightly"},
			{"key": "RETENTION_DAYS", "value": "${GOCRON_REGRESSION_RETENTION}"},
			{"key": "LITERAL", "value": "no expansion here"},
		},
	}})

	if err := loadTestConfig(v); err != nil {
		t.Fatalf("expected env keys to pass validation, got: %v", err)
	}

	job := testStore.JobByName("env-expansion-job")
	if job == nil {
		t.Fatal("expected the job to be loaded")
	}

	envs := testStore.EnvsForJob(job)
	expected := map[string]string{
		"BACKUP_DIR":     "/srv/backups/nightly",
		"RETENTION_DAYS": "7",
		"LITERAL":        "no expansion here",
	}
	for key, want := range expected {
		if got := os.ExpandEnv(envs.Data[key]); got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}
}

func TestGetCommandsForJob_IncludesPreAndPostCommands(t *testing.T) {
	setConfigForTest(t, Config{
		JobDefaults: JobDefaults{
			PreCommands:  []string{"pre-1", "pre-2"},
			PostCommands: []string{"post-1"},
		},
		Jobs: []Job{{
			Name:     "job-1",
			Commands: []string{"run-1", "run-2"},
		}},
	})

	job := Job{
		Name:     "job-1",
		Commands: []string{"run-1", "run-2"},
	}
	commands := testStore.CommandsForJob(&job)
	expected := []string{"pre-1", "pre-2", "run-1", "run-2", "post-1"}

	if !reflect.DeepEqual(commands, expected) {
		t.Fatalf("unexpected commands: got %#v want %#v", commands, expected)
	}
}

func TestGetJobsCron_UsesJobCronOrDefault(t *testing.T) {
	setConfigForTest(t, Config{
		JobDefaults: JobDefaults{Cron: "0 3 * * *"},
	})

	jobWithCron := Job{Name: "with-cron", Cron: "0 1 * * *"}
	if got := testStore.CronForJob(&jobWithCron); got != "0 1 * * *" {
		t.Fatalf("unexpected cron for job with explicit cron: %q", got)
	}

	jobWithoutCron := Job{Name: "without-cron"}
	if got := testStore.CronForJob(&jobWithoutCron); got != "0 3 * * *" {
		t.Fatalf("unexpected cron fallback to default: %q", got)
	}
}

func TestGetTimeoutForJob_UsesJobTimeoutOrDefault(t *testing.T) {
	setConfigForTest(t, Config{
		JobDefaults: JobDefaults{Timeout: 10 * time.Second},
	})

	jobWithTimeout := Job{Name: "with-timeout", Timeout: ptr(90 * time.Second)}
	if got := testStore.TimeoutForJob(&jobWithTimeout); got != 90*time.Second {
		t.Fatalf("unexpected timeout for job with explicit timeout: %v", got)
	}

	jobWithoutTimeout := Job{Name: "without-timeout"}
	if got := testStore.TimeoutForJob(&jobWithoutTimeout); got != 10*time.Second {
		t.Fatalf("unexpected timeout fallback to default: %v", got)
	}
}

func TestGetTimeoutForJob_ReturnsZeroWhenNeitherSet(t *testing.T) {
	setConfigForTest(t, Config{})

	job := Job{Name: "no-timeout"}
	if got := testStore.TimeoutForJob(&job); got != 0 {
		t.Fatalf("expected 0 timeout when neither job nor default set, got %v", got)
	}
}

func TestGetRetriesForJob_UsesJobRetriesOrDefault(t *testing.T) {
	setConfigForTest(t, Config{
		JobDefaults: JobDefaults{Retries: 1},
	})

	jobWithRetries := Job{Name: "with-retries", Retries: ptr(3)}
	if got := testStore.RetriesForJob(&jobWithRetries); got != 3 {
		t.Fatalf("unexpected retries for job with explicit retries: %d", got)
	}

	jobWithoutRetries := Job{Name: "without-retries"}
	if got := testStore.RetriesForJob(&jobWithoutRetries); got != 1 {
		t.Fatalf("unexpected retries fallback to default: %d", got)
	}
}

func TestGetRetriesForJob_ReturnsZeroWhenNeitherSet(t *testing.T) {
	setConfigForTest(t, Config{})

	job := Job{Name: "no-retries"}
	if got := testStore.RetriesForJob(&job); got != 0 {
		t.Fatalf("expected 0 retries when neither job nor default set, got %d", got)
	}
}

func TestGetAllCrons_GroupsJobsAndSkipsDisabledCron(t *testing.T) {
	setConfigForTest(t, Config{
		JobDefaults: JobDefaults{Cron: "0 5 * * *"},
		Jobs: []Job{
			{Name: "job-a", Cron: "0 1 * * *", DisableCron: false},
			{Name: "job-b", DisableCron: false},
			{Name: "job-c", DisableCron: true},
			{Name: "job-d", Cron: "0 1 * * *", DisableCron: false},
		},
	})

	crons := testStore.AllCrons()

	if len(crons) != 2 {
		t.Fatalf("unexpected cron group count: got %d want 2", len(crons))
	}

	oneAMJobs, ok := crons["0 1 * * *"]
	if !ok {
		t.Fatal("expected cron group 0 1 * * * to exist")
	}
	if len(oneAMJobs) != 2 {
		t.Fatalf("unexpected number of jobs for 0 1 * * *: got %d want 2", len(oneAMJobs))
	}

	defaultJobs, ok := crons["0 5 * * *"]
	if !ok {
		t.Fatal("expected default cron group 0 5 * * * to exist")
	}
	if len(defaultJobs) != 1 || defaultJobs[0].Name != "job-b" {
		t.Fatalf("unexpected jobs for default cron: %#v", defaultJobs)
	}
	for _, jobs := range crons {
		for _, job := range jobs {
			if job.Name == "job-c" {
				t.Fatal("expected disable_cron job to be excluded from cron groups")
			}
		}
	}
}

func TestLoadRepoConfigFile_ValidatesAndParses(t *testing.T) {
	prevTZ, hadTZ := os.LookupEnv("TZ")
	t.Cleanup(func() {
		if hadTZ {
			_ = os.Setenv("TZ", prevTZ)
		} else {
			_ = os.Unsetenv("TZ")
		}
	})

	repoConfig := filepath.Join("..", "config", "config.example.yaml")
	if _, err := os.Stat(repoConfig); err != nil {
		t.Skipf("example config file not found: %v", err)
	}

	v := viper.New()
	v.SetConfigFile(repoConfig)
	if err := v.ReadInConfig(); err != nil {
		t.Fatalf("failed to read repo config: %v", err)
	}

	if err := loadTestConfig(v); err != nil {
		t.Fatalf("repo config should validate, got: %v", err)
	}

	jobs := testStore.Jobs()
	if len(jobs) == 0 {
		t.Fatal("expected jobs from repo config, got none")
	}

	expectedJobs := map[string]struct{}{
		"Example Scheduled Happy Path": {},
		"Example Continue On Failure":  {},
		"Example Env Expansion":        {},
		"Example Timeout And Retries":  {},
		"Example Manual Long Running":  {},
	}
	for _, job := range jobs {
		delete(expectedJobs, job.Name)
		if job.Name == "Example Timeout And Retries" {
			if job.Timeout == nil || *job.Timeout != 30*time.Second {
				t.Fatalf("expected 30s timeout, got %v", job.Timeout)
			}
			if job.Retries == nil || *job.Retries != 2 {
				t.Fatalf("expected 2 retries, got %v", job.Retries)
			}
		}
	}
	if len(expectedJobs) > 0 {
		t.Fatalf("missing expected jobs from repo config: %v", expectedJobs)
	}
}

func TestNew_CreatesAndLoadsDefaultStarterJobs(t *testing.T) {
	prevTZ, hadTZ := os.LookupEnv("TZ")
	t.Cleanup(func() {
		if hadTZ {
			_ = os.Setenv("TZ", prevTZ)
		} else {
			_ = os.Unsetenv("TZ")
		}
	})

	configPath := filepath.Join(t.TempDir(), "config.yaml")

	store, err := New(configPath)
	if err != nil {
		t.Fatalf("expected config to load, got error: %v", err)
	}
	testStore = store

	if _, err := os.Stat(configPath); err != nil {
		t.Fatalf("expected config file to be created, got error: %v", err)
	}

	written, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("expected to read the created config file: %v", err)
	}
	// A fresh boot must hand the user the commented reference config verbatim.
	if string(written) != string(defaultConfig) {
		t.Fatal("expected the created config to equal the embedded example config")
	}

	jobs := testStore.Jobs()
	if len(jobs) != 5 {
		t.Fatalf("unexpected number of loaded default jobs: got %d want 5", len(jobs))
	}

	if got := testStore.DBLocation(); got != filepath.Dir(configPath) {
		t.Fatalf("unexpected default db location: got %q want %q", got, filepath.Dir(configPath))
	}
	if got := testStore.DBName(); got != "db.sqlite" {
		t.Fatalf("unexpected default db name: got %q want %q", got, "db.sqlite")
	}
}

func TestGetDBLocation_UsesConfiguredLocation(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "config.yaml")
	testStore = &Store{filePath: configPath, cfg: Config{DB: DBSettings{Location: "./custom-db"}}}
	if got := testStore.DBLocation(); got != filepath.Join(filepath.Dir(configPath), "custom-db") {
		t.Fatalf("unexpected db location: %q", got)
	}
}

func TestGetDBLocation_UsesConfiguredAbsoluteLocation(t *testing.T) {
	absolute := filepath.Join(t.TempDir(), "db")
	setConfigForTest(t, Config{DB: DBSettings{Location: absolute}})
	if got := testStore.DBLocation(); got != filepath.Clean(absolute) {
		t.Fatalf("unexpected absolute db location: %q", got)
	}
}

func TestGetDBLocation_DefaultsToConfigFolder(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "config.yaml")
	store := &Store{filePath: configPath}
	if got := store.DBLocation(); got != filepath.Dir(configPath) {
		t.Fatalf("unexpected default db location: %q", got)
	}
}

func TestGetDBName_UsesConfiguredName(t *testing.T) {
	setConfigForTest(t, Config{DB: DBSettings{Name: "jobs.sqlite3"}})
	if got := testStore.DBName(); got != "jobs.sqlite3" {
		t.Fatalf("unexpected db name: %q", got)
	}
}

func TestGetDBName_NormalizesToFileName(t *testing.T) {
	setConfigForTest(t, Config{DB: DBSettings{Name: "nested/path/jobs.sqlite"}})
	if got := testStore.DBName(); got != "jobs.sqlite" {
		t.Fatalf("unexpected normalized db name: %q", got)
	}
}

func TestStoreFolder_ReflectsFilePath(t *testing.T) {
	store := NewStore("./tmp-folder-test/my-config.yaml")
	if folder := store.Folder(); folder != filepath.Join("tmp-folder-test") {
		t.Fatalf("unexpected config folder path: %q", folder)
	}
}

func TestGetLogLevel_AllValues(t *testing.T) {
	cases := []struct {
		level string
		want  slog.Level
	}{
		{"debug", slog.LevelDebug},
		{"warn", slog.LevelWarn},
		{"error", slog.LevelError},
		{"info", slog.LevelInfo},
		{"DEBUG", slog.LevelDebug},
	}

	for _, tc := range cases {
		v := baseConfig()
		v.Set("log_level", tc.level)
		if err := loadTestConfig(v); err != nil {
			t.Fatalf("log_level %q should be accepted, got: %v", tc.level, err)
		}

		if got := testStore.LogLevel(); got != tc.want {
			t.Errorf("GetLogLevel(%q) = %v, want %v", tc.level, got, tc.want)
		}
	}
}

func TestValidateAndLoadConfig_RejectsUnknownLogLevel(t *testing.T) {
	v := baseConfig()
	v.Set("log_level", "verbose")

	err := loadTestConfig(v)
	if err == nil {
		t.Fatal("expected an error for an unknown log level, got nil")
	}
	if !strings.Contains(err.Error(), "unknown name") {
		t.Fatalf("unexpected error message:\n%s", err)
	}
}

func TestGetServer_FormatsAddressAndPort(t *testing.T) {
	setConfigForTest(t, Config{
		Server: ServerSettings{Address: "127.0.0.1", Port: 9000},
	})
	if got := testStore.Server(); got != "127.0.0.1:9000" {
		t.Fatalf("unexpected server string: %q", got)
	}
}

func TestGetLocation_ResolvesConfiguredZone(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatalf("failed to load test location: %v", err)
	}

	setConfigForTest(t, Config{TimeZone: berlin})

	if got := testStore.Location().String(); got != "Europe/Berlin" {
		t.Fatalf("expected Europe/Berlin, got %q", got)
	}
}

func TestValidateAndLoadConfig_ParsesTimezone(t *testing.T) {
	v := baseConfig()
	v.Set("time_zone", "Europe/Berlin")
	if err := loadTestConfig(v); err != nil {
		t.Fatalf("failed to load config: %v", err)
	}

	if got := testStore.Location().String(); got != "Europe/Berlin" {
		t.Fatalf("expected Europe/Berlin, got %q", got)
	}
}

func TestValidateAndLoadConfig_RejectsUnknownTimezone(t *testing.T) {
	v := baseConfig()
	v.Set("time_zone", "Mars/Olympus_Mons")

	err := loadTestConfig(v)
	if err == nil {
		t.Fatal("expected an error for an unknown time zone, got nil")
	}
	if !strings.Contains(err.Error(), "unknown time zone") {
		t.Fatalf("unexpected error message:\n%s", err)
	}
}

// The TZ environment variable is inherited by job commands, so a reload has to
// republish it alongside the scheduler location.
func TestValidateAndLoadConfig_ExportsTimezone(t *testing.T) {
	previous, hadTZ := os.LookupEnv("TZ")
	t.Cleanup(func() {
		if hadTZ {
			_ = os.Setenv("TZ", previous)
		} else {
			_ = os.Unsetenv("TZ")
		}
	})

	v := baseConfig()
	v.Set("time_zone", "Europe/Berlin")
	if err := loadTestConfig(v); err != nil {
		t.Fatalf("failed to load config: %v", err)
	}

	if got := os.Getenv("TZ"); got != "Europe/Berlin" {
		t.Fatalf("expected TZ=Europe/Berlin, got %q", got)
	}
}

func TestGetLocation_UsesSystemDefaultWhenUnset(t *testing.T) {
	setConfigForTest(t, Config{})

	if got := testStore.Location(); got != time.Local {
		t.Fatalf("expected time.Local when no zone is configured, got %v", got)
	}
}

// Without a configured zone nothing may be published to TZ, so job commands keep
// inheriting whatever zone the container itself runs in.
func TestValidateAndLoadConfig_LeavesTimezoneUnsetWhenAbsent(t *testing.T) {
	previous, hadTZ := os.LookupEnv("TZ")
	t.Cleanup(func() {
		if hadTZ {
			_ = os.Setenv("TZ", previous)
		} else {
			_ = os.Unsetenv("TZ")
		}
	})

	_ = os.Setenv("TZ", "America/New_York")

	v := viper.New()
	v.Set("server.address", "127.0.0.1")
	v.Set("server.port", 8156)
	v.Set("jobs", []map[string]any{{
		"name":     "Timezone Test Job",
		"commands": []string{"echo test"},
	}})

	if err := loadTestConfig(v); err != nil {
		t.Fatalf("failed to load config: %v", err)
	}

	if got := os.Getenv("TZ"); got != "America/New_York" {
		t.Fatalf("expected the container zone to survive an absent time_zone, got %q", got)
	}
	if got := testStore.Location(); got != time.Local {
		t.Fatalf("expected the system default location, got %v", got)
	}
}

// The default slog handler reads this variable, so every config load — boot and
// reload alike — has to move it.
func TestLogLevelVar_FollowsConfigReload(t *testing.T) {
	v := baseConfig()
	v.Set("log_level", "info")
	if err := loadTestConfig(v); err != nil {
		t.Fatalf("failed to load config: %v", err)
	}

	if got := testStore.LogLevelVar().Level(); got != slog.LevelInfo {
		t.Fatalf("expected INFO after load, got %v", got)
	}

	v.Set("log_level", "debug")
	if err := loadTestConfig(v); err != nil {
		t.Fatalf("failed to reload config: %v", err)
	}

	if got := testStore.LogLevelVar().Level(); got != slog.LevelDebug {
		t.Fatalf("expected DEBUG after reload, got %v", got)
	}
}

func TestGetHealthcheck_ReturnsConfigValue(t *testing.T) {
	setConfigForTest(t, Config{
		HealthCheck: HealthCheck{Type: "GET"},
	})
	if got := testStore.Healthcheck().Type; got != "GET" {
		t.Fatalf("unexpected healthcheck type: %q", got)
	}
}

func TestGetTrustedProxies_ReturnsConfiguredEntries(t *testing.T) {
	setConfigForTest(t, Config{
		Server: ServerSettings{TrustedProxies: []string{"10.0.0.0/8"}},
	})
	if got := testStore.TrustedProxies(); len(got) != 1 || got[0] != "10.0.0.0/8" {
		t.Fatalf("unexpected trusted proxies: %v", got)
	}
}

// An unset cors block must stay permissive so existing deployments keep working.
func TestGetCORSSettings_DefaultsToWildcardOrigin(t *testing.T) {
	setConfigForTest(t, Config{})

	settings := testStore.CORS()
	if len(settings.AllowOrigins) != 1 || settings.AllowOrigins[0] != "*" {
		t.Fatalf("expected wildcard origin default, got %v", settings.AllowOrigins)
	}
}

func TestGetCORSSettings_UsesConfiguredValues(t *testing.T) {
	setConfigForTest(t, Config{
		Server: ServerSettings{
			CORS: CORSSettings{
				AllowOrigins: []string{"https://example.com"},
			},
		},
	})

	settings := testStore.CORS()
	if len(settings.AllowOrigins) != 1 || settings.AllowOrigins[0] != "https://example.com" {
		t.Fatalf("unexpected origins: %v", settings.AllowOrigins)
	}
}

func TestGetRateLimitSettings_DefaultsToDisabled(t *testing.T) {
	setConfigForTest(t, Config{Server: ServerSettings{}})

	if testStore.RateLimit().Enabled {
		t.Fatal("expected rate limiting to be disabled by default")
	}
}

func TestGetRateLimitSettings_ReturnsConfiguredValues(t *testing.T) {
	setConfigForTest(t, Config{
		Server: ServerSettings{
			RateLimit: RateLimitSettings{Enabled: true, Rate: 5, Burst: 10},
		},
	})

	settings := testStore.RateLimit()
	if !settings.Enabled || settings.Rate != 5 || settings.Burst != 10 {
		t.Fatalf("unexpected rate limit settings: %+v", settings)
	}
}

func TestGetDeleteRunsAfterDays_ReturnsConfigValue(t *testing.T) {
	setConfigForTest(t, Config{DeleteRunsAfterDays: 14})
	if got := testStore.DeleteRunsAfterDays(); got != 14 {
		t.Fatalf("unexpected delete runs after days: %d", got)
	}
}

func TestGetTerminalSettings_ReturnsConfigValue(t *testing.T) {
	setConfigForTest(t, Config{
		Terminal: TerminalSettings{AllowAllCommands: true},
	})
	if !testStore.TerminalSettings().AllowAllCommands {
		t.Fatal("expected allow_all_commands to be true")
	}
}

func TestSoftware_ReturnsConfiguredEntries(t *testing.T) {
	setConfigForTest(t, Config{
		Software: []Software{{Name: "git", Version: "2.47.0"}},
	})

	software := testStore.Software()
	if len(software) != 1 || software[0].Name != "git" {
		t.Fatalf("unexpected software list: %v", software)
	}
	software[0].Name = "Mutated"
	if got := testStore.Software()[0].Name; got != "git" {
		t.Fatalf("expected software list to be cloned, got %q", got)
	}
}

func TestSlugifyJobName(t *testing.T) {
	cases := []struct {
		input string
		want  string
	}{
		{"Example Scheduled Happy Path", "example-scheduled-happy-path"},
		{"Backup_2026 / Prod", "backup_2026-prod"},
		{"", ""},
		{"   ", ""},
		{"  Spaced  Out  ", "spaced-out"},
		{"Bäckup Tëst", "backup-test"},
		{"Special!@#Chars$%^", "special-at-chars"},
		{"日本語ジョブ", "ri-ben-yu-ziyobu"},
	}
	for _, tc := range cases {
		if got := slugifyJobName(tc.input); got != tc.want {
			t.Errorf("slugifyJobName(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
}

func TestValidateAndLoadConfig_AssignsJobSlug(t *testing.T) {
	v := viper.New()
	v.Set("time_zone", "UTC")
	v.Set("server.address", "127.0.0.1")
	v.Set("server.port", 8156)
	v.Set("jobs", []map[string]any{{
		"name":     "Example Scheduled Happy Path",
		"commands": []string{"echo test"},
	}})

	if err := loadTestConfig(v); err != nil {
		t.Fatalf("expected valid config, got: %v", err)
	}

	jobs := testStore.Jobs()
	if len(jobs) != 1 {
		t.Fatalf("expected one job, got %d", len(jobs))
	}
	if jobs[0].Slug != "example-scheduled-happy-path" {
		t.Fatalf("unexpected job slug: %q", jobs[0].Slug)
	}
}

func TestValidateAndLoadConfig_RejectsJobNameWithoutSlug(t *testing.T) {
	v := baseConfig()
	v.Set("jobs", []map[string]any{{
		"name":     "!!!",
		"commands": []string{"echo test"},
	}})

	err := loadTestConfig(v)
	if err == nil {
		t.Fatal("expected a job name without a slug to be rejected")
	}
	if !strings.Contains(err.Error(), "non-empty slug") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestValidateAndLoadConfig_RejectsDuplicateJobSlug(t *testing.T) {
	v := viper.New()
	v.Set("time_zone", "UTC")
	v.Set("server.address", "127.0.0.1")
	v.Set("server.port", 8156)
	v.Set("jobs", []map[string]any{
		{
			"name":     "Nightly Backup",
			"commands": []string{"echo test"},
		},
		{
			"name":     "Nightly-Backup",
			"commands": []string{"echo test"},
		},
	})

	err := loadTestConfig(v)
	if err == nil {
		t.Fatal("expected duplicate slug validation error, got nil")
	}
	if !strings.Contains(err.Error(), "collides") {
		t.Fatalf("expected collision validation error, got: %v", err)
	}
}

func TestValidateAndLoadConfig_RejectsJobWithoutCommands(t *testing.T) {
	cases := []struct {
		name string
		job  map[string]any
		want string
	}{
		{"empty list", map[string]any{"name": "No Commands", "commands": []string{}}, "commands"},
		{"empty entry", map[string]any{"name": "Blank Command", "commands": []string{""}}, "commands[0]"},
		{"whitespace entry", map[string]any{"name": "Whitespace Command", "commands": []string{"   \t\n"}}, "commands[0]"},
		{"whitespace after command", map[string]any{"name": "Mixed Commands", "commands": []string{"echo ok", "  "}}, "commands[1]"},
		{"omitted", map[string]any{"name": "Missing Commands"}, "commands"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v := viper.New()
			v.Set("time_zone", "UTC")
			v.Set("server.address", "127.0.0.1")
			v.Set("server.port", 8156)
			v.Set("jobs", []map[string]any{tc.job})

			err := loadTestConfig(v)
			if err == nil {
				t.Fatal("expected a validation error, got nil")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected the error to mention %q, got: %v", tc.want, err)
			}
		})
	}
}

func TestValidateAndLoadConfig_RejectsInvalidDuration(t *testing.T) {
	v := viper.New()
	v.Set("time_zone", "UTC")
	v.Set("server.address", "127.0.0.1")
	v.Set("server.port", 8156)
	v.Set("jobs", []map[string]any{{
		"name":     "Bad Timeout",
		"timeout":  "not-a-duration",
		"commands": []string{"echo test"},
	}})

	err := loadTestConfig(v)
	if err == nil {
		t.Fatal("expected unmarshal error for invalid duration, got nil")
	}
}

func TestValidateAndLoadConfig_RejectsNegativeTimeout(t *testing.T) {
	v := viper.New()
	v.Set("time_zone", "UTC")
	v.Set("server.address", "127.0.0.1")
	v.Set("server.port", 8156)
	v.Set("jobs", []map[string]any{{
		"name":     "Negative Timeout",
		"timeout":  "-5s",
		"commands": []string{"echo test"},
	}})

	err := loadTestConfig(v)
	if err == nil {
		t.Fatal("expected validation error for negative timeout, got nil")
	}
}

func TestValidateAndLoadConfig_AcceptsValidDuration(t *testing.T) {
	v := viper.New()
	v.Set("time_zone", "UTC")
	v.Set("server.address", "127.0.0.1")
	v.Set("server.port", 8156)
	v.Set("jobs", []map[string]any{{
		"name":     "Good Timeout",
		"timeout":  "90s",
		"commands": []string{"echo test"},
	}})

	if err := loadTestConfig(v); err != nil {
		t.Fatalf("expected valid config, got: %v", err)
	}

	jobs := testStore.Jobs()
	if jobs[0].Timeout == nil || *jobs[0].Timeout != 90*time.Second {
		t.Fatalf("expected 90s timeout, got %v", jobs[0].Timeout)
	}
}

func TestValidateAndLoadConfig_RejectsInvalidCron(t *testing.T) {
	v := viper.New()
	v.Set("time_zone", "UTC")
	v.Set("server.address", "127.0.0.1")
	v.Set("server.port", 8156)
	v.Set("jobs", []map[string]any{{
		"name":     "Bad Cron",
		"cron":     "not a cron",
		"commands": []string{"echo test"},
	}})

	err := loadTestConfig(v)
	if err == nil {
		t.Fatal("expected validation error for invalid cron, got nil")
	}
}

func TestValidateAndLoadConfig_AcceptsValidCron(t *testing.T) {
	v := viper.New()
	v.Set("time_zone", "UTC")
	v.Set("server.address", "127.0.0.1")
	v.Set("server.port", 8156)
	v.Set("jobs", []map[string]any{{
		"name":     "Good Cron",
		"cron":     "0 5 * * 0",
		"commands": []string{"echo test"},
	}})

	if err := loadTestConfig(v); err != nil {
		t.Fatalf("expected valid config, got: %v", err)
	}
}

func TestValidateAndLoadConfig_AcceptsValidTrustedProxies(t *testing.T) {
	v := viper.New()
	v.Set("time_zone", "UTC")
	v.Set("server.address", "127.0.0.1")
	v.Set("server.port", 8156)
	v.Set("server.trusted_proxies", []string{"10.0.0.0/8", "192.168.0.0/16"})
	v.Set("jobs", []map[string]any{{
		"name":     "Proxy Job",
		"commands": []string{"echo test"},
	}})

	if err := loadTestConfig(v); err != nil {
		t.Fatalf("expected valid config, got: %v", err)
	}
	if got := testStore.TrustedProxies(); len(got) != 2 {
		t.Fatalf("expected 2 trusted proxies, got %v", got)
	}
}

func TestValidateAndLoadConfig_RejectsInvalidTrustedProxyCIDR(t *testing.T) {
	v := viper.New()
	v.Set("time_zone", "UTC")
	v.Set("server.address", "127.0.0.1")
	v.Set("server.port", 8156)
	v.Set("server.trusted_proxies", []string{"not-a-cidr"})
	v.Set("jobs", []map[string]any{{
		"name":     "Proxy Job",
		"commands": []string{"echo test"},
	}})

	if err := loadTestConfig(v); err == nil {
		t.Fatal("expected validation error for invalid CIDR, got nil")
	}
}

func TestValidateAndLoadConfig_SplitsStringEnvOverrideForTrustedProxies(t *testing.T) {
	t.Setenv("GC_SERVER_TRUSTED_PROXIES", "10.0.0.0/8,192.168.0.0/16")

	v := bindEnvKeys(baseConfig())

	if err := loadTestConfig(v); err != nil {
		t.Fatalf("failed to load config: %v", err)
	}

	proxies := testStore.TrustedProxies()
	if len(proxies) != 2 || proxies[0] != "10.0.0.0/8" || proxies[1] != "192.168.0.0/16" {
		t.Fatalf("expected split trusted proxies, got %v", proxies)
	}
}

func TestValidateAndLoadConfig_SplitsStringEnvOverrideForCORSOrigins(t *testing.T) {
	t.Setenv("GC_SERVER_CORS_ALLOW_ORIGINS", "https://a.example.com,https://b.example.com")

	v := bindEnvKeys(baseConfig())

	if err := loadTestConfig(v); err != nil {
		t.Fatalf("failed to load config: %v", err)
	}

	origins := testStore.CORS().AllowOrigins
	if len(origins) != 2 || origins[1] != "https://b.example.com" {
		t.Fatalf("expected split cors origins, got %v", origins)
	}
}

func TestValidateAndLoadConfig_EmptyStringEnvOverrideYieldsEmptyList(t *testing.T) {
	t.Setenv("GC_SERVER_TRUSTED_PROXIES", "")

	v := bindEnvKeys(baseConfig())

	if err := loadTestConfig(v); err != nil {
		t.Fatalf("failed to load config: %v", err)
	}

	if got := testStore.TrustedProxies(); len(got) != 0 {
		t.Fatalf("expected empty effective trusted proxies, got %v", got)
	}
}

// bindEnvKeys mirrors the env wiring from New so override tests can exercise
// ValidateAndLoadConfig without a config file.
func bindEnvKeys(v *viper.Viper) *viper.Viper {
	for _, key := range envBoundKeys {
		_ = v.BindEnv(key)
	}
	v.AutomaticEnv()
	v.SetEnvPrefix("GC")
	v.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	return v
}

// BindEnv must make overrides work for keys the config file never mentions,
// not only for keys backed by SetDefault.
func TestValidateAndLoadConfig_AppliesEnvOverridesWithoutFileKeys(t *testing.T) {
	t.Setenv("GC_LOG_LEVEL", "debug")
	t.Setenv("GC_DELETE_RUNS_AFTER_DAYS", "3")
	t.Setenv("GC_SERVER_APP_URL", "https://x.example.com")
	t.Setenv("GC_HEALTHCHECK_TYPE", "GET")
	t.Setenv("GC_AUTH_OIDC_CLIENT_SECRET", "injected-secret")

	v := bindEnvKeys(baseConfig())

	if err := loadTestConfig(v); err != nil {
		t.Fatalf("failed to load config: %v", err)
	}

	if got := testStore.LogLevel(); got != slog.LevelDebug {
		t.Fatalf("expected debug log level, got %v", got)
	}
	if got := testStore.DeleteRunsAfterDays(); got != 3 {
		t.Fatalf("expected 3 delete runs days, got %v", got)
	}
	if got := testStore.AppURL(); got != "https://x.example.com" {
		t.Fatalf("expected app url override, got %q", got)
	}
	if got := testStore.Healthcheck().Type; got != "GET" {
		t.Fatalf("expected healthcheck type override, got %q", got)
	}
	if got := testStore.Auth().OIDC.ClientSecret; got != "injected-secret" {
		t.Fatalf("expected client secret override, got %q", got)
	}
}

func TestValidateAndLoadConfig_DefaultsToNoParallelJobs(t *testing.T) {
	v := baseConfig()
	if err := loadTestConfig(v); err != nil {
		t.Fatalf("failed to load config: %v", err)
	}

	if len(testStore.snapshot().Execution.Parallel) != 0 {
		t.Fatal("expected execution.parallel to default to an empty list")
	}
}

func TestValidateAndLoadConfig_ResolvesParallelBucketsToSlugs(t *testing.T) {
	v := baseConfig()
	v.Set("jobs", []map[string]any{
		{"name": "Nightly Backup", "commands": []string{"echo one"}},
		{"name": "Daily Report", "commands": []string{"echo two"}},
	})
	v.Set("execution.parallel", []map[string]any{
		{"name": "Backups", "jobs": []string{"Nightly Backup"}},
		{"name": "Reports", "jobs": []string{"daily-report"}},
	})

	if err := loadTestConfig(v); err != nil {
		t.Fatalf("failed to load config: %v", err)
	}

	parallel := testStore.snapshot().Execution.Parallel
	want := []ParallelBucket{
		{Name: "Backups", Jobs: []string{"nightly-backup"}},
		{Name: "Reports", Jobs: []string{"daily-report"}},
	}
	if !reflect.DeepEqual(parallel, want) {
		t.Fatalf("unexpected parallel buckets: got %v want %v", parallel, want)
	}

	buckets := testStore.ParallelBuckets()
	if !reflect.DeepEqual(buckets, want) {
		t.Fatalf("unexpected store parallel buckets: got %v want %v", buckets, want)
	}
	buckets[0].Name = "Mutated"
	if got := testStore.ParallelBuckets()[0].Name; got != "Backups" {
		t.Fatalf("expected parallel buckets to be cloned, got %q", got)
	}
}

func TestValidateAndLoadConfig_RejectsUnknownParallelJob(t *testing.T) {
	v := baseConfig()
	v.Set("execution.parallel", []map[string]any{
		{"name": "Backups", "jobs": []string{"Missing Job"}},
	})

	err := loadTestConfig(v)
	if err == nil {
		t.Fatal("expected unknown parallel job to be rejected")
	}
	if !strings.Contains(err.Error(), "Missing Job") {
		t.Fatalf("expected error to name the unknown job, got: %v", err)
	}
}

func TestValidateAndLoadConfig_RejectsBlankParallelJob(t *testing.T) {
	v := baseConfig()
	v.Set("execution.parallel", []map[string]any{
		{"name": "Backups", "jobs": []string{"   "}},
	})

	if err := loadTestConfig(v); err == nil {
		t.Fatal("expected blank parallel job entry to be rejected")
	}
}

func TestValidateAndLoadConfig_RejectsParallelBucketWithoutJobs(t *testing.T) {
	cases := []struct {
		name   string
		bucket map[string]any
		want   string
	}{
		{"empty list", map[string]any{"name": "Backups", "jobs": []string{}}, "execution.parallel[0].jobs"},
		{"nil", map[string]any{"name": "Backups", "jobs": nil}, "execution.parallel[0].jobs"},
		{"empty entry", map[string]any{"name": "Backups", "jobs": []string{""}}, "execution.parallel[0].jobs[0]"},
		{"whitespace entry", map[string]any{"name": "Backups", "jobs": []string{"   \t\n"}}, "execution.parallel[0].jobs[0]"},
		{"omitted", map[string]any{"name": "Backups"}, "execution.parallel[0].jobs"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v := baseConfig()
			v.Set("execution.parallel", []map[string]any{tc.bucket})

			err := loadTestConfig(v)
			if err == nil {
				t.Fatal("expected a validation error, got nil")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected the error to mention %q, got: %v", tc.want, err)
			}
		})
	}
}

func TestValidateAndLoadConfig_AllowsJobInMultipleParallelBuckets(t *testing.T) {
	v := baseConfig()
	v.Set("jobs", []map[string]any{
		{"name": "Nightly Backup", "commands": []string{"echo one"}},
	})
	v.Set("execution.parallel", []map[string]any{
		{"name": "Backups", "jobs": []string{"Nightly Backup"}},
		{"name": "Cleanup", "jobs": []string{"nightly-backup"}},
	})

	if err := loadTestConfig(v); err != nil {
		t.Fatalf("expected a job listed in two buckets to be allowed, got: %v", err)
	}

	job := testStore.JobByName("nightly-backup")
	buckets := testStore.BucketsForJob(job)
	want := []string{"Backups", "Cleanup"}
	if !reflect.DeepEqual(buckets, want) {
		t.Fatalf("unexpected buckets for job: got %v want %v", buckets, want)
	}
}

func TestValidateAndLoadConfig_DeduplicatesMatchingJobWithinBucket(t *testing.T) {
	v := baseConfig()
	v.Set("jobs", []map[string]any{
		{"name": "Nightly Backup", "commands": []string{"echo one"}},
	})
	v.Set("execution.parallel", []map[string]any{
		{"name": "Backups", "jobs": []string{"Nightly Backup", "nightly-backup"}},
	})

	if err := loadTestConfig(v); err != nil {
		t.Fatalf("expected duplicate match within a bucket to load, got: %v", err)
	}

	parallel := testStore.snapshot().Execution.Parallel
	want := []ParallelBucket{{Name: "Backups", Jobs: []string{"nightly-backup"}}}
	if !reflect.DeepEqual(parallel, want) {
		t.Fatalf("unexpected parallel buckets: got %v want %v", parallel, want)
	}
}

func TestBucketsForJob_ReturnsEmptyWhenJobUnassigned(t *testing.T) {
	setConfigForTest(t, Config{
		Jobs: []Job{{Name: "manual-only", Slug: "manual-only"}},
	})

	if buckets := testStore.BucketsForJob(&Job{Name: "manual-only", Slug: "manual-only"}); len(buckets) != 0 {
		t.Fatalf("expected no buckets for unassigned job, got %v", buckets)
	}
	if buckets := testStore.BucketsForJob(nil); len(buckets) != 0 {
		t.Fatalf("expected no buckets for nil job, got %v", buckets)
	}
}

func TestValidateAndLoadConfig_RejectsDuplicateParallelBucketName(t *testing.T) {
	v := baseConfig()
	v.Set("jobs", []map[string]any{
		{"name": "Nightly Backup", "commands": []string{"echo one"}},
		{"name": "Daily Report", "commands": []string{"echo two"}},
	})
	v.Set("execution.parallel", []map[string]any{
		{"name": "Backups", "jobs": []string{"Nightly Backup"}},
		{"name": "backups", "jobs": []string{"Daily Report"}},
	})

	err := loadTestConfig(v)
	if err == nil {
		t.Fatal("expected duplicate bucket names to be rejected")
	}
	if !strings.Contains(err.Error(), "duplicated") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestValidateAndLoadConfig_RejectsBlankParallelBucketName(t *testing.T) {
	v := baseConfig()
	v.Set("execution.parallel", []map[string]any{
		{"name": "   ", "jobs": []string{"Auth Config Job"}},
	})

	if err := loadTestConfig(v); err == nil {
		t.Fatal("expected blank parallel bucket name to be rejected")
	}
}

// Enabling the rate limiter without a positive rate would create a limiter that
// blocks everything, so it must be rejected rather than silently misbehaving.
func TestValidateAndLoadConfig_RejectsEnabledRateLimitWithoutRate(t *testing.T) {
	v := viper.New()
	v.Set("time_zone", "UTC")
	v.Set("server.address", "127.0.0.1")
	v.Set("server.port", 8156)
	v.Set("server.rate_limit.enabled", true)
	v.Set("server.rate_limit.rate", 0)
	v.Set("jobs", []map[string]any{{
		"name":     "Rate Limit Job",
		"commands": []string{"echo test"},
	}})

	if err := loadTestConfig(v); err == nil {
		t.Fatal("expected validation error for rate limit without rate, got nil")
	}
}

func TestValidateAndLoadConfig_AcceptsEnabledRateLimit(t *testing.T) {
	v := viper.New()
	v.Set("time_zone", "UTC")
	v.Set("server.address", "127.0.0.1")
	v.Set("server.port", 8156)
	v.Set("server.rate_limit.enabled", true)
	v.Set("server.rate_limit.rate", 12)
	v.Set("server.rate_limit.burst", 24)
	v.Set("jobs", []map[string]any{{
		"name":     "Rate Limit Job",
		"commands": []string{"echo test"},
	}})

	if err := loadTestConfig(v); err != nil {
		t.Fatalf("expected valid config, got: %v", err)
	}

	settings := testStore.RateLimit()
	if !settings.Enabled || settings.Rate != 12 || settings.Burst != 24 {
		t.Fatalf("unexpected rate limit settings: %+v", settings)
	}
}

func TestValidateAndLoadConfig_ParsesTimeoutAndRetries(t *testing.T) {
	v := viper.New()
	v.Set("time_zone", "UTC")
	v.Set("server.address", "127.0.0.1")
	v.Set("server.port", 8156)
	v.Set("jobs", []map[string]any{{
		"name":     "With Timeout And Retries",
		"timeout":  "90s",
		"retries":  3,
		"commands": []string{"echo test"},
	}})

	if err := loadTestConfig(v); err != nil {
		t.Fatalf("expected valid config, got: %v", err)
	}

	jobs := testStore.Jobs()
	if jobs[0].Timeout == nil || *jobs[0].Timeout != 90*time.Second {
		t.Fatalf("expected 90s timeout, got %v", jobs[0].Timeout)
	}
	if jobs[0].Retries == nil || *jobs[0].Retries != 3 {
		t.Fatalf("expected 3 retries, got %v", jobs[0].Retries)
	}
}

func TestGetJobByName_MatchesBySlug(t *testing.T) {
	setConfigForTest(t, Config{
		Jobs: []Job{
			{Name: "Nightly Backup", Slug: "nightly-backup"},
			{Name: "Daily Report", Slug: "daily-report"},
		},
	})

	job := testStore.JobByName("nightly-backup")
	if job == nil {
		t.Fatal("expected job for slug nightly-backup, got nil")
	}
	if job.Name != "Nightly Backup" {
		t.Fatalf("unexpected job name: %q", job.Name)
	}
}

func TestGetJobByName_MatchesByNameCaseInsensitive(t *testing.T) {
	setConfigForTest(t, Config{
		Jobs: []Job{
			{Name: "Nightly Backup", Slug: "nightly-backup"},
		},
	})

	job := testStore.JobByName("NIGHTLY BACKUP")
	if job == nil {
		t.Fatal("expected job for name NIGHTLY BACKUP, got nil")
	}
	if job.Slug != "nightly-backup" {
		t.Fatalf("unexpected job slug: %q", job.Slug)
	}
}

func TestGetJobByName_ReturnsNilWhenNotFound(t *testing.T) {
	setConfigForTest(t, Config{
		Jobs: []Job{
			{Name: "Nightly Backup", Slug: "nightly-backup"},
		},
	})

	if job := testStore.JobByName("nonexistent"); job != nil {
		t.Fatalf("expected nil for nonexistent job, got %#v", job)
	}
}

func TestGetJobByName_ReturnsNilWhenNoJobs(t *testing.T) {
	setConfigForTest(t, Config{})

	if job := testStore.JobByName("anything"); job != nil {
		t.Fatalf("expected nil for empty jobs, got %#v", job)
	}
}

func baseConfig() *viper.Viper {
	v := viper.New()
	v.Set("time_zone", "UTC")
	v.Set("server.address", "127.0.0.1")
	v.Set("server.port", 8156)
	v.Set("jobs", []map[string]any{{
		"name":     "Auth Config Job",
		"commands": []string{"echo test"},
	}})
	return v
}

func TestValidateAndLoadConfig_AcceptsValidOIDC(t *testing.T) {
	v := baseConfig()
	v.Set("auth.oidc.enabled", true)
	v.Set("auth.oidc.issuer_url", "https://sso.example.com")
	v.Set("auth.oidc.client_id", "gocron")
	v.Set("auth.oidc.client_secret", "secret")

	if err := loadTestConfig(v); err != nil {
		t.Fatalf("expected valid OIDC config, got: %v", err)
	}

	settings := testStore.Auth().OIDC
	if !settings.Enabled {
		t.Fatal("expected OIDC to be enabled")
	}
	if settings.ClientID != "gocron" {
		t.Fatalf("unexpected client id: %q", settings.ClientID)
	}
}

// Enabling SSO without provider details would leave the login redirect pointing
// nowhere, so every required field must be reported.
func TestValidateAndLoadConfig_RejectsOIDCEnabledWithoutProviderFields(t *testing.T) {
	v := baseConfig()
	v.Set("auth.oidc.enabled", true)

	err := loadTestConfig(v)
	if err == nil {
		t.Fatal("expected validation error for incomplete OIDC config, got nil")
	}

	for _, field := range []string{"auth.oidc.issuer_url", "auth.oidc.client_id", "auth.oidc.client_secret"} {
		if !strings.Contains(err.Error(), field) {
			t.Errorf("expected %q in error:\n%s", field, err)
		}
	}
	if !strings.Contains(err.Error(), "is a required field") {
		t.Errorf("expected required message in error:\n%s", err)
	}
}

func TestValidateAndLoadConfig_AppliesOIDCDefaults(t *testing.T) {
	v := baseConfig()
	v.Set("auth.oidc.enabled", true)
	v.Set("auth.oidc.issuer_url", "https://sso.example.com")
	v.Set("auth.oidc.client_id", "gocron")
	v.Set("auth.oidc.client_secret", "secret")

	if err := loadTestConfig(v); err != nil {
		t.Fatalf("expected valid OIDC config, got: %v", err)
	}

	// Unset optional values stay at their zero value on this path; the viper
	// defaults registered in New() apply them for real runs, and the auth
	// service falls back when it reads them.
	settings := testStore.Auth().OIDC
	if settings.SessionTTL != 0 {
		t.Fatalf("unexpected session ttl: %v", settings.SessionTTL)
	}
	if settings.CookieSecure {
		t.Fatal("expected cookie_secure to be false by default")
	}
}

// The issuer is compared byte-for-byte against the id_token `iss` claim.
func TestValidateAndLoadConfig_RejectsIssuerWithTrailingSlash(t *testing.T) {
	v := baseConfig()
	v.Set("auth.oidc.enabled", true)
	v.Set("auth.oidc.issuer_url", "https://sso.example.com/")
	v.Set("auth.oidc.client_id", "gocron")
	v.Set("auth.oidc.client_secret", "secret")

	err := loadTestConfig(v)
	if err == nil {
		t.Fatal("expected validation error for trailing slash issuer, got nil")
	}
	if !strings.Contains(err.Error(), "auth.oidc.issuer_url must not end with '/'") {
		t.Fatalf("unexpected error message:\n%s", err)
	}
}

// Users get one line per problem pointing at the configuration key, instead of
// validator's raw struct-field dump.
func TestValidateAndLoadConfig_ReportsReadableMultipleErrors(t *testing.T) {
	v := baseConfig()
	v.Set("server.address", "not-an-ip")
	v.Set("server.port", 80)

	err := loadTestConfig(v)
	if err == nil {
		t.Fatal("expected validation error, got nil")
	}

	message := err.Error()
	if !strings.HasPrefix(message, "configuration validation failed:\n") {
		t.Fatalf("unexpected error prefix: %q", message)
	}

	lines := strings.Split(message, "\n")
	if len(lines) < 3 {
		t.Fatalf("expected one line per violation, got %d:\n%s", len(lines), message)
	}
	for _, expected := range []string{
		"- server.address must be a valid IPv4 address",
		"- server.port must be 1,024 or greater",
	} {
		if !strings.Contains(message, expected) {
			t.Errorf("expected %q in error:\n%s", expected, message)
		}
	}
	if strings.Contains(message, "GlobalConfig.") {
		t.Errorf("expected configuration keys instead of Go field names:\n%s", message)
	}
}

func TestGetJobByName_PrefersSlugOverName(t *testing.T) {
	setConfigForTest(t, Config{
		Jobs: []Job{
			{Name: "duplicate-slug", Slug: "other-name"},
			{Name: "other-name", Slug: "duplicate-slug"},
		},
	})

	job := testStore.JobByName("other-name")
	if job == nil {
		t.Fatal("expected job matching slug other-name, got nil")
	}
	if job.Slug != "other-name" {
		t.Fatalf("expected first job with slug other-name, got slug %q", job.Slug)
	}
}

func TestGetDBName_DefaultsWhenEmpty(t *testing.T) {
	setConfigForTest(t, Config{DB: DBSettings{Name: ""}})
	if got := testStore.DBName(); got != "db.sqlite" {
		t.Fatalf("expected default db name, got %q", got)
	}
}

func TestGetDBName_DefaultsWhenDot(t *testing.T) {
	setConfigForTest(t, Config{DB: DBSettings{Name: "."}})
	if got := testStore.DBName(); got != "db.sqlite" {
		t.Fatalf("expected default db name for dot, got %q", got)
	}
}

func TestGetDBName_DefaultsWhenSeparatorOnly(t *testing.T) {
	setConfigForTest(t, Config{DB: DBSettings{Name: "/"}})
	if got := testStore.DBName(); got != "db.sqlite" {
		t.Fatalf("expected default db name for separator, got %q", got)
	}
}

func TestGetAllCrons_IncludesSelectionDisabledJobs(t *testing.T) {
	setConfigForTest(t, Config{
		Jobs: []Job{
			{Name: "selected-disabled", Slug: "selected-disabled", Cron: "0 1 * * *", Disabled: true},
		},
	})

	crons := testStore.AllCrons()
	if len(crons["0 1 * * *"]) != 1 {
		t.Fatalf("expected selection-disabled job to remain scheduled, got %#v", crons)
	}
}

func TestGetAllCrons_SkipsJobsWithEmptyCronAndNoDefault(t *testing.T) {
	setConfigForTest(t, Config{
		Jobs: []Job{
			{Name: "manual-only", Slug: "manual-only"},
		},
	})

	crons := testStore.AllCrons()
	if len(crons) != 0 {
		t.Fatalf("expected no cron groups for job without cron, got %d", len(crons))
	}
}

func TestGetAllCrons_SkipsDisabledCronWithEmptyResolvedCron(t *testing.T) {
	setConfigForTest(t, Config{
		Jobs: []Job{
			{Name: "no-cron", Slug: "no-cron", DisableCron: true},
		},
	})

	crons := testStore.AllCrons()
	if len(crons) != 0 {
		t.Fatalf("expected no cron groups, got %d", len(crons))
	}
}

func TestGetAllCrons_ReturnsEmptyMapWhenNoJobs(t *testing.T) {
	setConfigForTest(t, Config{})

	crons := testStore.AllCrons()
	if len(crons) != 0 {
		t.Fatalf("expected empty cron map, got %d", len(crons))
	}
}

// A trailing slash or path in an origin silently never matches at runtime.
func TestValidateAndLoadConfig_RejectsInvalidCORSOrigins(t *testing.T) {
	for _, origin := range []string{"not a url", "https://example.com/", "example.com", "https://example.com/path"} {
		t.Run(origin, func(t *testing.T) {
			v := baseConfig()
			v.Set("server.cors.allow_origins", []string{origin})

			err := loadTestConfig(v)
			if err == nil {
				t.Fatalf("expected validation error for origin %q, got nil", origin)
			}
			if !strings.Contains(err.Error(), "server.cors.allow_origins") {
				t.Fatalf("unexpected error message:\n%s", err)
			}
		})
	}
}

func TestValidateAndLoadConfig_AcceptsValidCORSOrigins(t *testing.T) {
	v := baseConfig()
	v.Set("server.cors.allow_origins", []string{"*", "https://example.com", "http://localhost:5173"})

	if err := loadTestConfig(v); err != nil {
		t.Fatalf("expected valid CORS origins, got: %v", err)
	}
}

// "FOO=BAR" would be exported under a different name than configured.
func TestValidateAndLoadConfig_RejectsMalformedEnvKey(t *testing.T) {
	v := baseConfig()
	v.Set("jobs", []map[string]any{{
		"name":     "Env Key Job",
		"commands": []string{"echo test"},
		"envs":     []map[string]string{{"key": "1INVALID", "value": "x"}},
	}})

	err := loadTestConfig(v)
	if err == nil {
		t.Fatal("expected validation error for malformed env key, got nil")
	}
	if !strings.Contains(err.Error(), "must be a valid environment variable name") {
		t.Fatalf("unexpected error message:\n%s", err)
	}
}

// Uppercase, snake_case and a leading underscore are all legitimate POSIX names
// and must keep working.
func TestValidateAndLoadConfig_AcceptsConventionalEnvKeys(t *testing.T) {
	v := baseConfig()
	v.Set("jobs", []map[string]any{{
		"name":     "Env Key Job",
		"commands": []string{"echo test"},
		"envs": []map[string]string{
			{"key": "UPPERCASE", "value": "1"},
			{"key": "SNAKE_CASE_NAME", "value": "2"},
			{"key": "_LEADING_UNDERSCORE", "value": "3"},
			{"key": "MixedCase9", "value": "4"},
		},
	}})

	if err := loadTestConfig(v); err != nil {
		t.Fatalf("expected conventional env keys to pass, got: %v", err)
	}
}

// The issuer is compared byte-for-byte against the id_token `iss` claim, and
// every other endpoint comes from discovery, so a bad issuer must be caught at
// startup rather than by every login attempt.
func TestValidateAndLoadConfig_RejectsIssuerThatIsNotAURL(t *testing.T) {
	v := baseConfig()
	v.Set("auth.oidc.enabled", true)
	v.Set("auth.oidc.issuer_url", "not a url")
	v.Set("auth.oidc.client_id", "gocron")
	v.Set("auth.oidc.client_secret", "secret")

	err := loadTestConfig(v)
	if err == nil {
		t.Fatal("expected validation error for a malformed issuer, got nil")
	}
	if !strings.Contains(err.Error(), "auth.oidc.issuer_url") {
		t.Fatalf("unexpected error message:\n%s", err)
	}
}

func TestGetRetriesForJob_ExplicitZeroOverridesDefault(t *testing.T) {
	setConfigForTest(t, Config{
		JobDefaults: JobDefaults{Retries: 2},
	})

	job := Job{Name: "no-retries", Retries: ptr(0)}
	if got := testStore.RetriesForJob(&job); got != 0 {
		t.Fatalf("expected an explicit retries: 0 to win over the default, got %d", got)
	}
}

func TestGetTimeoutForJob_ExplicitZeroOverridesDefault(t *testing.T) {
	setConfigForTest(t, Config{
		JobDefaults: JobDefaults{Timeout: 10 * time.Second},
	})

	job := Job{Name: "no-timeout", Timeout: ptr(time.Duration(0))}
	if got := testStore.TimeoutForJob(&job); got != 0 {
		t.Fatalf("expected an explicit timeout: 0s to win over the default, got %v", got)
	}
}

func TestValidateAndLoadConfig_KeepsExplicitZeroRetriesAndTimeout(t *testing.T) {
	v := baseConfig()
	v.Set("job_defaults.retries", 2)
	v.Set("job_defaults.timeout", "10s")
	v.Set("jobs", []map[string]any{{
		"name":     "Explicit Zero Job",
		"retries":  0,
		"timeout":  "0s",
		"commands": []string{"echo test"},
	}})

	if err := loadTestConfig(v); err != nil {
		t.Fatalf("failed to load config: %v", err)
	}

	job := testStore.JobByName("Explicit Zero Job")
	if job == nil {
		t.Fatal("expected the job to be loaded")
	}
	if got := testStore.RetriesForJob(job); got != 0 {
		t.Fatalf("expected retries: 0 from the config file, got %d", got)
	}
	if got := testStore.TimeoutForJob(job); got != 0 {
		t.Fatalf("expected timeout: 0s from the config file, got %v", got)
	}
}

func TestValidateAndLoadConfig_ExpandsHealthcheckEnvStrings(t *testing.T) {
	t.Setenv("HC_HOST", "status.example.com")
	t.Setenv("HC_TOKEN", "secret-token")
	t.Setenv("HC_BODY", "backup")
	t.Setenv("HC_PARAM", "true")

	v := baseConfig()
	v.Set("healthcheck.authorization", "Bearer ${HC_TOKEN}")
	v.Set("healthcheck.start.url", "https://${HC_HOST}/start")
	v.Set("healthcheck.start.body", `{"job":"${HC_BODY}"}`)
	v.Set("healthcheck.start.params", map[string]any{"success": "${HC_PARAM}", "count": 3})

	if err := loadTestConfig(v); err != nil {
		t.Fatalf("failed to load config: %v", err)
	}

	hc := testStore.Healthcheck()
	if hc.Authorization != "Bearer secret-token" {
		t.Fatalf("unexpected authorization: %q", hc.Authorization)
	}
	if hc.Start.Url != "https://status.example.com/start" {
		t.Fatalf("unexpected start url: %q", hc.Start.Url)
	}
	if hc.Start.Body != `{"job":"backup"}` {
		t.Fatalf("unexpected start body: %q", hc.Start.Body)
	}
	if hc.Start.Params["success"] != "true" || hc.Start.Params["count"] != 3 {
		t.Fatalf("unexpected start params: %#v", hc.Start.Params)
	}
}
