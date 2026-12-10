package services

import (
	"fmt"
	"os"
	"strings"
	"sync"

	"github.com/flohoss/gocron/config"
)

var envMu sync.Mutex

// envScope sets a job's environment variables. The returned restore puts the
// previous values back and releases the env mutex guarding the scope.
func envScope(envs config.OrderedEnvs) (restore func(), keys []string) {
	envMu.Lock()

	type previous struct {
		key   string
		value string
		found bool
	}

	undo := make([]previous, 0, len(envs.Order))
	for _, key := range envs.Order {
		value, found := os.LookupEnv(key)
		undo = append(undo, previous{key: key, value: value, found: found})
		os.Setenv(key, os.ExpandEnv(envs.Data[key]))
	}

	restore = func() {
		defer envMu.Unlock()
		for i := len(undo) - 1; i >= 0; i-- {
			p := undo[i]
			if p.found {
				os.Setenv(p.key, p.value)
			} else {
				os.Unsetenv(p.key)
			}
		}
	}

	return restore, envs.Order
}

func envKeysMessage(keys []string) string {
	return fmt.Sprintf("Setting environment variables: %s", strings.Join(keys, ", "))
}
