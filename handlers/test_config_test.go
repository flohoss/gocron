package handlers

import (
	"testing"

	"github.com/spf13/viper"

	"github.com/flohoss/gocron/config"
)

func newTestConfigStore(t *testing.T) *config.Store {
	t.Helper()

	store := config.NewStore("")
	loadTestConfig(t, store)
	return store
}

func loadTestConfig(t *testing.T, store *config.Store) {
	t.Helper()

	v := viper.New()
	v.Set("time_zone", "UTC")
	v.Set("server.address", "127.0.0.1")
	v.Set("server.port", 8156)
	v.Set("jobs", []map[string]any{{
		"name":     "Router Test Job",
		"commands": []string{"echo test"},
	}})
	if err := store.Load(v); err != nil {
		t.Fatalf("failed to load test config: %v", err)
	}
}

func loadServerConfig(t *testing.T, store *config.Store, configure func(v *viper.Viper)) {
	t.Helper()

	v := viper.New()
	v.Set("time_zone", "UTC")
	v.Set("server.address", "127.0.0.1")
	v.Set("server.port", 8156)
	v.Set("jobs", []map[string]any{{
		"name":     "Router Test Job",
		"commands": []string{"echo test"},
	}})
	configure(v)
	if err := store.Load(v); err != nil {
		t.Fatalf("failed to load test config: %v", err)
	}
}

func loadRateLimitConfig(t *testing.T, store *config.Store, enabled bool, rate float64, burst int) {
	t.Helper()
	loadServerConfig(t, store, func(v *viper.Viper) {
		v.Set("server.rate_limit.enabled", enabled)
		v.Set("server.rate_limit.rate", rate)
		v.Set("server.rate_limit.burst", burst)
	})
}

func loadCORSOrigins(t *testing.T, store *config.Store, origins []string) {
	t.Helper()
	loadServerConfig(t, store, func(v *viper.Viper) {
		v.Set("server.cors.allow_origins", origins)
	})
}

func loadTrustedProxies(t *testing.T, store *config.Store, proxies []string) {
	t.Helper()
	loadServerConfig(t, store, func(v *viper.Viper) {
		v.Set("server.trusted_proxies", proxies)
	})
}
