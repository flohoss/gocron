package config

import (
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/spf13/viper"
)

const reloadDebounce = 2 * time.Second

type Store struct {
	mu       sync.RWMutex
	cfg      Config
	filePath string
	logLevel slog.LevelVar
	v        *viper.Viper
}

func New(configFilePath string) (*Store, error) {
	store := NewStore(configFilePath)
	if err := os.MkdirAll(store.Folder(), os.ModePerm); err != nil {
		return nil, fmt.Errorf("failed to create configuration directory: %w", err)
	}

	v := viper.New()
	v.SetDefault("server.address", "0.0.0.0")
	v.SetDefault("server.port", 8156)
	v.SetDefault("server.rate_limit.rate", 20)

	for _, key := range envBoundKeys {
		_ = v.BindEnv(key)
	}

	v.SetConfigFile(store.File())
	v.SetEnvPrefix("GC")
	v.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))

	if err := v.ReadInConfig(); err != nil {
		var notFound viper.ConfigFileNotFoundError
		if !errors.As(err, &notFound) && !errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("failed to read configuration file: %w", err)
		}

		if err := os.WriteFile(store.File(), defaultConfig, 0o644); err != nil {
			return nil, fmt.Errorf("failed to write example configuration: %w", err)
		}

		if err := v.ReadInConfig(); err != nil {
			return nil, fmt.Errorf("failed to read written example configuration: %w", err)
		}
	}

	v.AutomaticEnv()
	store.v = v

	if err := store.Load(v); err != nil {
		return nil, err
	}

	return store, nil
}

func NewStore(configFilePath string) *Store {
	if configFilePath == "" {
		configFilePath = DefaultConfigFile
	}

	return &Store{filePath: filepath.Clean(configFilePath)}
}

func (s *Store) Load(v *viper.Viper) error {
	parsed, err := parse(v)
	if err != nil {
		return err
	}

	s.mu.Lock()
	s.cfg = parsed
	s.mu.Unlock()

	s.logLevel.Set(parsed.LogLevel)

	if parsed.TimeZone != nil {
		_ = os.Setenv("TZ", parsed.TimeZone.String())
	}

	if parsed.Auth.OIDC.Enabled && parsed.Server.AppUrl == "" {
		slog.Warn("OIDC is enabled without server.app_url; the callback URL is derived from the request")
	}

	return nil
}

func (s *Store) Watch(onReload func()) {
	if s.v == nil {
		return
	}

	var (
		mu    sync.Mutex
		timer *time.Timer
	)

	s.v.OnConfigChange(func(fsnotify.Event) {
		mu.Lock()
		defer mu.Unlock()

		if timer != nil {
			timer.Stop()
		}
		timer = time.AfterFunc(reloadDebounce, func() {
			if err := s.Load(s.v); err != nil {
				slog.Error("Failed to reload configuration, keeping old settings", "error", err)
				return
			}
			onReload()
		})
	})
	s.v.WatchConfig()
}

func (s *Store) snapshot() Config {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cfg
}

func (s *Store) File() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.filePath
}

func (s *Store) Folder() string {
	return filepath.Dir(s.File())
}

func (s *Store) DBLocation() string {
	s.mu.RLock()
	configPath := s.filePath
	dbLocation := s.cfg.DB.Location
	defer s.mu.RUnlock()

	baseDir := filepath.Dir(configPath)
	if dbLocation == "" {
		return baseDir
	}
	if filepath.IsAbs(dbLocation) {
		return filepath.Clean(dbLocation)
	}

	return filepath.Clean(filepath.Join(baseDir, dbLocation))
}

func (s *Store) DBName() string {
	s.mu.RLock()
	name := s.cfg.DB.Name
	defer s.mu.RUnlock()

	if name == "" {
		return "db.sqlite"
	}

	cleanName := filepath.Base(filepath.Clean(name))
	if cleanName == "." || cleanName == string(filepath.Separator) {
		return "db.sqlite"
	}

	return cleanName
}

func (s *Store) LogLevel() slog.Level {
	return s.logLevel.Level()
}

func (s *Store) LogLevelVar() *slog.LevelVar {
	return &s.logLevel
}

func (s *Store) Location() *time.Location {
	return s.snapshot().Location()
}

func (s *Store) Jobs() []Job {
	return slices.Clone(s.snapshot().Jobs)
}

func (s *Store) JobByName(name string) *Job {
	return s.snapshot().JobByName(name)
}

func (s *Store) IsParallelJob(job *Job) bool {
	return s.snapshot().IsParallelJob(job)
}

func (s *Store) BucketForJob(job *Job) string {
	return s.snapshot().BucketForJob(job)
}

func (s *Store) EnvsForJob(job *Job) OrderedEnvs {
	return s.snapshot().EnvsForJob(job)
}

func (s *Store) CommandsForJob(job *Job) []string {
	return s.snapshot().CommandsForJob(job)
}

func (s *Store) Healthcheck() HealthCheck {
	return s.snapshot().ResolvedHealthCheck()
}

func (s *Store) Software() []Software {
	return slices.Clone(s.snapshot().Software)
}

func (s *Store) DeleteRunsAfterDays() int {
	return s.snapshot().DeleteRunsAfterDays
}

func (s *Store) Server() string {
	cfg := s.snapshot()
	return fmt.Sprintf("%s:%d", cfg.Server.Address, cfg.Server.Port)
}

func (s *Store) CORS() CORSSettings {
	return s.snapshot().CORS()
}

func (s *Store) RateLimit() RateLimitSettings {
	return s.snapshot().Server.RateLimit
}

func (s *Store) TrustedProxies() []string {
	return slices.Clone(s.snapshot().Server.TrustedProxies)
}

func (s *Store) AppURL() string {
	return s.snapshot().Server.AppUrl
}

func (s *Store) CronForJob(job *Job) string {
	return s.snapshot().CronForJob(job)
}

func (s *Store) TimeoutForJob(job *Job) time.Duration {
	return s.snapshot().TimeoutForJob(job)
}

func (s *Store) RetriesForJob(job *Job) int {
	return s.snapshot().RetriesForJob(job)
}

func (s *Store) AllCrons() map[string][]Job {
	return s.snapshot().AllCrons()
}

func (s *Store) TerminalSettings() TerminalSettings {
	return s.snapshot().Terminal
}

func (s *Store) Auth() AuthSettings {
	return s.snapshot().Auth
}

func (s *Store) EnableAllJobs() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.cfg.Jobs {
		s.cfg.Jobs[i].Disabled = false
	}
}

func (s *Store) DisableAllJobs() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.cfg.Jobs {
		s.cfg.Jobs[i].Disabled = true
	}
}

func (s *Store) EnableScheduledJobs() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.cfg.Jobs {
		s.cfg.Jobs[i].Disabled = s.cfg.Jobs[i].DisableCron
	}
}

func (s *Store) EnableNonScheduledJobs() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.cfg.Jobs {
		s.cfg.Jobs[i].Disabled = !s.cfg.Jobs[i].DisableCron
	}
}

func (s *Store) ToggleDisabledJob(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := slices.IndexFunc(s.cfg.Jobs, func(job Job) bool {
		return strings.EqualFold(job.Name, name)
	})
	if idx == -1 {
		return fmt.Errorf("job %q not found", name)
	}
	s.cfg.Jobs[idx].Disabled = !s.cfg.Jobs[idx].Disabled
	return nil
}

func (s *Store) ToggleDisabledBucket(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	bucketIdx := slices.IndexFunc(s.cfg.Execution.Parallel, func(bucket ParallelBucket) bool {
		return strings.EqualFold(bucket.Name, name)
	})
	if bucketIdx == -1 {
		return fmt.Errorf("bucket %q not found", name)
	}
	bucket := s.cfg.Execution.Parallel[bucketIdx]

	allEnabled := !slices.ContainsFunc(s.cfg.Jobs, func(job Job) bool {
		return slices.Contains(bucket.Jobs, job.Slug) && job.Disabled
	})

	for _, slug := range bucket.Jobs {
		idx := slices.IndexFunc(s.cfg.Jobs, func(job Job) bool {
			return job.Slug == slug
		})
		if idx != -1 {
			s.cfg.Jobs[idx].Disabled = allEnabled
		}
	}
	return nil
}
