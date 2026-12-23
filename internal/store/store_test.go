package store

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestPurgeIfOutdated_RemovesWriteAheadLogSideFiles(t *testing.T) {
	// Purging has to remove the WAL side files too, or the recreated database
	// inherits stale pages.
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "purge.sqlite")
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if err := os.WriteFile(dbPath+suffix, []byte("stale"), 0o644); err != nil {
			t.Fatalf("failed to create %s: %v", dbPath+suffix, err)
		}
	}

	if err := purgeIfOutdated(context.Background(), dbPath); err != nil {
		t.Fatalf("failed to purge outdated database: %v", err)
	}

	for _, suffix := range []string{"", "-wal", "-shm"} {
		if _, err := os.Stat(dbPath + suffix); !os.IsNotExist(err) {
			t.Fatalf("expected %s to be removed, got err %v", dbPath+suffix, err)
		}
	}
}
