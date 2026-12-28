package config

import (
	_ "embed"
	"fmt"
	"log/slog"
	"reflect"
	"slices"
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/go-viper/mapstructure/v2"
	goslug "github.com/gosimple/slug"
	"github.com/spf13/viper"

	"github.com/flohoss/gocron/internal/validate"
)

const DefaultConfigFile = "./config/config.yaml"

//go:embed config.example.yaml
var defaultConfig []byte

type Config struct {
	LogLevel            slog.Level        `mapstructure:"log_level"`
	TimeZone            *time.Location    `mapstructure:"time_zone"`
	DeleteRunsAfterDays int               `mapstructure:"delete_runs_after_days" validate:"gte=0"`
	DB                  DBSettings        `mapstructure:"db"`
	Jobs                []Job             `mapstructure:"jobs" validate:"omitempty,dive"`
	JobDefaults         JobDefaults       `mapstructure:"job_defaults"`
	Execution           ExecutionSettings `mapstructure:"execution"`
	HealthCheck         HealthCheck       `mapstructure:"healthcheck" validate:"omitempty"`
	Server              ServerSettings    `mapstructure:"server"`
	Terminal            TerminalSettings  `mapstructure:"terminal" validate:"omitempty"`
	Software            []Software        `mapstructure:"software" validate:"omitempty,dive"`
	Auth                AuthSettings      `mapstructure:"auth" validate:"omitempty"`
}

type DBSettings struct {
	Location string `mapstructure:"location"`
	Name     string `mapstructure:"name"`
}

type Software struct {
	Name    string `mapstructure:"name" validate:"required"`
	Version string `mapstructure:"version"`
}

type ServerSettings struct {
	Address        string            `mapstructure:"address" validate:"required,ipv4"`
	Port           int               `mapstructure:"port" validate:"required,gte=1024,lte=65535"`
	TrustedProxies []string          `mapstructure:"trusted_proxies" validate:"omitempty,dive,cidr"`
	AppUrl         string            `mapstructure:"app_url" validate:"omitempty,url,endsnotwith=/"`
	CORS           CORSSettings      `mapstructure:"cors"`
	RateLimit      RateLimitSettings `mapstructure:"rate_limit"`
}

type CORSSettings struct {
	AllowOrigins []string `mapstructure:"allow_origins" validate:"omitempty,dive,omitempty,cors_origin"`
}

type RateLimitSettings struct {
	Enabled bool    `mapstructure:"enabled"`
	Rate    float64 `mapstructure:"rate" validate:"gte=0"`
	Burst   int     `mapstructure:"burst" validate:"gte=0"`
}

type Env struct {
	Key   string `mapstructure:"key" validate:"required,env_key"`
	Value string `mapstructure:"value" validate:"required"`
}

type Job struct {
	Name            string         `mapstructure:"name" validate:"required" json:"name"`
	Slug            string         `mapstructure:"-" json:"slug"`
	Cron            string         `mapstructure:"cron" validate:"omitempty,cron" json:"cron"`
	DisableCron     bool           `mapstructure:"disable_cron" json:"disable_cron"`
	DisableFailFast bool           `mapstructure:"disable_fail_fast" json:"disable_fail_fast"`
	Timeout         *time.Duration `mapstructure:"timeout" validate:"omitempty,gte=0" json:"timeout,omitempty"`
	Retries         *int           `mapstructure:"retries" validate:"omitempty,gte=0" json:"retries,omitempty"`
	Envs            []Env          `mapstructure:"envs" validate:"dive" json:"-"`
	Commands        []string       `mapstructure:"commands" validate:"min=1,dive,not_blank" json:"-"`
	Disabled        bool           `json:"disabled"`
}

type JobState struct {
	Name     string `json:"name" minLength:"1" maxLength:"255" doc:"job name or slug"`
	Disabled bool   `json:"disabled" doc:"desired disabled state"`
}

type JobDefaults struct {
	Cron         string        `mapstructure:"cron" validate:"omitempty,cron"`
	Timeout      time.Duration `mapstructure:"timeout" validate:"gte=0"`
	Retries      int           `mapstructure:"retries" validate:"gte=0"`
	Envs         []Env         `mapstructure:"envs" validate:"dive"`
	PreCommands  []string      `mapstructure:"pre_commands"`
	PostCommands []string      `mapstructure:"post_commands"`
}

type ParallelBucket struct {
	Name string   `mapstructure:"name" json:"name" validate:"required,not_blank"`
	Jobs []string `mapstructure:"jobs" json:"jobs" validate:"min=1,dive,not_blank"`
}

type ExecutionSettings struct {
	Parallel []ParallelBucket `mapstructure:"parallel" validate:"omitempty,dive"`
}

type HealthCheck struct {
	Authorization string `mapstructure:"authorization"`
	Type          string `mapstructure:"type" validate:"omitempty,oneof=HEAD GET POST"`
	Start         Url    `mapstructure:"start" validate:"omitempty"`
	End           Url    `mapstructure:"end" validate:"omitempty"`
	Failure       Url    `mapstructure:"failure" validate:"omitempty"`
}

type Url struct {
	Url    string         `mapstructure:"url" validate:"required,url"`
	Params map[string]any `mapstructure:"params"`
	Body   string         `mapstructure:"body"`
}

type AllowedCommands struct {
	AllowAllArgs bool     `mapstructure:"allow_all_args"`
	Args         []string `mapstructure:"args"`
	// New field to store pre-processed arguments
	AllowedArgsMap map[string]struct{}
}

type TerminalSettings struct {
	AllowAllCommands bool                       `mapstructure:"allow_all_commands"`
	AllowedCommands  map[string]AllowedCommands `mapstructure:"allowed_commands" validate:"required_if=AllowAllCommands false,dive"`
}

type AuthSettings struct {
	OIDC OIDCSettings `mapstructure:"oidc" validate:"omitempty"`
}

type OIDCSettings struct {
	Enabled      bool          `mapstructure:"enabled"`
	IssuerURL    string        `mapstructure:"issuer_url" validate:"required_if=Enabled true,omitempty,url,endsnotwith=/"`
	ClientID     string        `mapstructure:"client_id" validate:"required_if=Enabled true"`
	ClientSecret string        `mapstructure:"client_secret" validate:"required_if=Enabled true"`
	SessionTTL   time.Duration `mapstructure:"session_ttl" validate:"gte=0"`
	CookieSecure bool          `mapstructure:"cookie_secure"`
}

// envBoundKeys lists every scalar config leaf bound to its GC_ environment
// override. BindEnv makes the override work regardless of whether the key is
// present in the config file; complex values (jobs, dives, maps) can only come
// from the file.
var envBoundKeys = []string{
	"log_level",
	"delete_runs_after_days",

	"db.location",
	"db.name",

	"server.address",
	"server.port",
	"server.app_url",
	"server.trusted_proxies",
	"server.cors.allow_origins",
	"server.rate_limit.enabled",
	"server.rate_limit.rate",
	"server.rate_limit.burst",

	"healthcheck.type",
	"healthcheck.authorization",
	"healthcheck.start.url",
	"healthcheck.end.url",
	"healthcheck.failure.url",

	"job_defaults.cron",
	"job_defaults.timeout",
	"job_defaults.retries",

	"terminal.allow_all_commands",

	"auth.oidc.enabled",
	"auth.oidc.issuer_url",
	"auth.oidc.client_id",
	"auth.oidc.client_secret",
	"auth.oidc.session_ttl",
	"auth.oidc.cookie_secure",
}

func slugifyJobName(name string) string {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return ""
	}

	return goslug.Make(trimmed)
}

// Do not replace with mapstructure.StringToTimeLocationHookFunc: it leaks the raw
// time.LoadLocation error, whose text is platform-dependent — a sandboxed darwin
// build surfaces "operation not permitted" (EACCES) for an unknown zone instead of
// "unknown time zone", while Linux returns ENOENT and falls through to tzdata.
// See TestValidateAndLoadConfig_RejectsUnknownTimezone.
func timeLocationDecodeHookFunc() mapstructure.DecodeHookFunc {
	return mapstructure.DecodeHookFuncType(func(from reflect.Type, to reflect.Type, data any) (any, error) {
		if from.Kind() != reflect.String || to != reflect.TypeOf(time.Local) {
			return data, nil
		}

		name := data.(string)
		location, err := time.LoadLocation(name)
		if err != nil {
			return nil, fmt.Errorf("unknown time zone %q: %w", name, err)
		}

		return location, nil
	})
}

func parse(v *viper.Viper) (Config, error) {
	var parsed Config
	decodeHook := mapstructure.ComposeDecodeHookFunc(
		mapstructure.StringToTimeDurationHookFunc(),
		mapstructure.StringToSliceHookFunc(","),
		timeLocationDecodeHookFunc(),
		mapstructure.TextUnmarshallerHookFunc(),
	)
	if err := v.Unmarshal(&parsed, viper.DecodeHook(decodeHook)); err != nil {
		return Config{}, fmt.Errorf("failed to unmarshal configuration: %w", err)
	}

	expandHealthCheck(&parsed.HealthCheck)
	parsed.Terminal.Hydrate()

	seenSlugs := make(map[string]string, len(parsed.Jobs))
	for i := range parsed.Jobs {
		parsed.Jobs[i].Slug = slugifyJobName(parsed.Jobs[i].Name)
		if parsed.Jobs[i].Slug == "" {
			return Config{}, fmt.Errorf("configuration validation failed: jobs[%d].name must produce a non-empty slug", i)
		}
		if previous, exists := seenSlugs[parsed.Jobs[i].Slug]; exists {
			return Config{}, fmt.Errorf("configuration validation failed: jobs[%d].name slug %q collides with job %q", i, parsed.Jobs[i].Slug, previous)
		}
		seenSlugs[parsed.Jobs[i].Slug] = parsed.Jobs[i].Name
	}

	if err := validate.Struct(parsed); err != nil {
		return Config{}, fmt.Errorf("configuration validation failed:\n%s", err)
	}

	parallelBuckets := make([]ParallelBucket, 0, len(parsed.Execution.Parallel))
	seenBuckets := make(map[string]struct{}, len(parsed.Execution.Parallel))
	seenParallel := make(map[string]struct{}, len(parsed.Execution.Parallel))
	for bucketIdx, bucket := range parsed.Execution.Parallel {
		bucketKey := strings.ToLower(strings.TrimSpace(bucket.Name))
		if _, exists := seenBuckets[bucketKey]; exists {
			return Config{}, fmt.Errorf("configuration validation failed: execution.parallel[%d].name %q is duplicated", bucketIdx, bucket.Name)
		}
		seenBuckets[bucketKey] = struct{}{}

		slugs := make([]string, 0, len(bucket.Jobs))
		for jobIdx, name := range bucket.Jobs {
			job := parsed.JobByName(name)
			if job == nil {
				return Config{}, fmt.Errorf("configuration validation failed: execution.parallel[%d].jobs[%d] %q does not match a configured job", bucketIdx, jobIdx, name)
			}
			if _, exists := seenParallel[job.Slug]; exists {
				return Config{}, fmt.Errorf("configuration validation failed: execution.parallel[%d].jobs[%d] %q is listed in more than one bucket", bucketIdx, jobIdx, name)
			}
			seenParallel[job.Slug] = struct{}{}
			slugs = append(slugs, job.Slug)
		}
		parallelBuckets = append(parallelBuckets, ParallelBucket{Name: bucket.Name, Jobs: slugs})
	}
	parsed.Execution.Parallel = parallelBuckets

	if parsed.Server.RateLimit.Enabled && parsed.Server.RateLimit.Rate <= 0 {
		return Config{}, fmt.Errorf("configuration validation failed: server.rate_limit.rate must be greater than 0 when the rate limiter is enabled")
	}

	return parsed, nil
}

func (c Config) Location() *time.Location {
	if c.TimeZone == nil {
		return time.Local
	}

	return c.TimeZone
}

func (c Config) JobByName(name string) *Job {
	for _, job := range c.Jobs {
		if job.Slug == name || strings.EqualFold(job.Name, name) {
			jobCopy := job
			return &jobCopy
		}
	}
	return nil
}

func (c Config) EnvsForJob(job *Job) OrderedEnvs {
	data := make(map[string]string)
	order := []string{}

	addEnv := func(key, value string) {
		if _, exists := data[key]; !exists {
			order = append(order, key)
		}
		data[key] = value
	}

	for _, env := range c.JobDefaults.Envs {
		addEnv(env.Key, env.Value)
	}

	for _, env := range job.Envs {
		addEnv(env.Key, env.Value)
	}

	return OrderedEnvs{Order: order, Data: data}
}

func (c Config) CommandsForJob(job *Job) []string {
	return slices.Concat(c.JobDefaults.PreCommands, job.Commands, c.JobDefaults.PostCommands)
}

func (c Config) ResolvedHealthCheck() HealthCheck {
	hc := c.HealthCheck
	if hc.Type == "" {
		hc.Type = "POST"
	}
	return hc
}

func (c Config) CORS() CORSSettings {
	settings := c.Server.CORS
	if len(settings.AllowOrigins) == 0 {
		settings.AllowOrigins = []string{"*"}
	}
	return settings
}

func (c Config) CronForJob(job *Job) string {
	if job.Cron == "" {
		return c.JobDefaults.Cron
	}
	return job.Cron
}

func (c Config) TimeoutForJob(job *Job) time.Duration {
	if job.Timeout != nil {
		return *job.Timeout
	}
	return c.JobDefaults.Timeout
}

func (c Config) RetriesForJob(job *Job) int {
	if job.Retries != nil {
		return *job.Retries
	}
	return c.JobDefaults.Retries
}

func (c Config) AllCrons() map[string][]Job {
	cronJobs := make(map[string][]Job)
	for _, job := range c.Jobs {
		if job.DisableCron {
			continue
		}
		cron := c.CronForJob(&job)
		if cron == "" {
			continue
		}
		cronJobs[cron] = append(cronJobs[cron], job)
	}
	return cronJobs
}

func (c Config) parallelBucketForJob(job *Job) (ParallelBucket, bool) {
	if job == nil {
		return ParallelBucket{}, false
	}
	idx := slices.IndexFunc(c.Execution.Parallel, func(bucket ParallelBucket) bool {
		return slices.Contains(bucket.Jobs, job.Slug)
	})
	if idx == -1 {
		return ParallelBucket{}, false
	}
	return c.Execution.Parallel[idx], true
}

func (c Config) IsParallelJob(job *Job) bool {
	_, ok := c.parallelBucketForJob(job)
	return ok
}

func (c Config) BucketForJob(job *Job) string {
	bucket, ok := c.parallelBucketForJob(job)
	if !ok {
		return ""
	}
	return bucket.Name
}

type OrderedEnvs struct {
	Order []string
	Data  map[string]string
}

func (s *TerminalSettings) Hydrate() {
	for cmdName, cmdConfig := range s.AllowedCommands {
		if len(cmdConfig.Args) > 0 {
			cmdConfig.AllowedArgsMap = make(map[string]struct{}, len(cmdConfig.Args))
			for _, arg := range cmdConfig.Args {
				cmdConfig.AllowedArgsMap[arg] = struct{}{}
			}
			s.AllowedCommands[cmdName] = cmdConfig
		}
	}
}
