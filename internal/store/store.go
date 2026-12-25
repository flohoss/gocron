package store

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"

	_ "github.com/glebarez/go-sqlite"

	"github.com/flohoss/gocron/config"
	"github.com/flohoss/gocron/internal/store/sqlc"
)

//go:embed schema.sql
var ddl string

const schemaVersion int64 = 1

// WAL keeps reads from blocking behind a running job's writes.
const sqliteDSN = "?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)"

func Open(cfg *config.Store) (*sql.DB, error) {
	dbLocation := cfg.DBLocation()
	dbName := cfg.DBName()

	ctx := context.Background()

	if err := os.MkdirAll(dbLocation, os.ModePerm); err != nil {
		return nil, err
	}

	dbPath := filepath.Join(dbLocation, dbName)

	if err := purgeIfOutdated(ctx, dbPath); err != nil {
		return nil, err
	}

	db, err := sql.Open("sqlite", dbPath+sqliteDSN)
	if err != nil {
		return nil, err
	}

	enableWriteAheadLog(ctx, db)

	if _, err := db.ExecContext(ctx, ddl); err != nil {
		slog.Warn("Failed to apply DDL, purging database and retrying", "path", dbPath, "error", err)
		if err := db.Close(); err != nil {
			return nil, err
		}
		if err := removeDatabase(dbPath); err != nil {
			return nil, err
		}
		db, err = sql.Open("sqlite", dbPath+sqliteDSN)
		if err != nil {
			return nil, err
		}
		enableWriteAheadLog(ctx, db)
		if _, err := db.ExecContext(ctx, ddl); err != nil {
			return nil, err
		}
	}

	if err := sqlc.New(db).SetSchemaVersion(ctx, schemaVersion); err != nil {
		return nil, err
	}

	return db, nil
}

func enableWriteAheadLog(ctx context.Context, db *sql.DB) {
	// WAL needs shared memory, which some network filesystems cannot provide.
	if _, err := db.ExecContext(ctx, "PRAGMA journal_mode=WAL"); err != nil {
		slog.Warn("Failed to enable WAL journal mode, falling back to the rollback journal", "error", err)
	}
}

func purgeIfOutdated(ctx context.Context, dbPath string) error {
	if _, err := os.Stat(dbPath); errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}

	db, err := sql.Open("sqlite", dbPath+sqliteDSN)
	if err != nil {
		return err
	}
	defer db.Close()

	version, err := sqlc.New(db).GetSchemaVersion(ctx)
	if err == nil && version == schemaVersion {
		return nil
	}

	if err != nil {
		slog.Warn("Database schema is unversioned, purging existing data", "path", dbPath, "error", err)
	} else {
		slog.Warn("Database schema is outdated, purging existing data", "path", dbPath, "version", version)
	}
	return removeDatabase(dbPath)
}

func removeDatabase(dbPath string) error {
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if err := os.Remove(dbPath + suffix); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}
