package services

import (
	"fmt"
	"strings"
)

func envKeysMessage(keys []string) string {
	return fmt.Sprintf("Setting environment variables: %s", strings.Join(keys, ", "))
}
