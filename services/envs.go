package services

import (
	"fmt"
	"os"
	"strings"

	"github.com/flohoss/gocron/config"
)

func envKeysMessage(keys []string) string {
	return fmt.Sprintf("Setting environment variables: %s", strings.Join(keys, ", "))
}

func environLookup(env []string) func(string) (string, bool) {
	return func(key string) (string, bool) {
		for i := len(env) - 1; i >= 0; i-- {
			if name, value, _ := strings.Cut(env[i], "="); name == key {
				return value, true
			}
		}
		return os.LookupEnv(key)
	}
}

func expansionLookup(lookup func(string) (string, bool)) func(string) string {
	return func(key string) string {
		if value, ok := lookup(key); ok {
			return value
		}
		return ""
	}
}

func jobEnvironment(envs config.OrderedEnvs) []string {
	base := os.Environ()
	env := make([]string, len(base), len(base)+len(envs.Order))
	copy(env, base)
	for _, key := range envs.Order {
		env = append(env, key+"="+os.Expand(envs.Data[key], expansionLookup(environLookup(env))))
	}
	return env
}
