// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/bitebait/otz/internal/config"
)

const (
	defaultSQLiteFile = "theforgottenserver.s3db"
	initSQLiteSchema  = "schemas/sqlite.sql"
)

func sqliteInitPath(path, configFile string) (string, error) {
	if path != "" {
		return path, nil
	}
	if configFile == "" {
		configFile = config.DefaultFile
	}
	if _, err := os.Stat(configFile); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return defaultSQLiteFile, nil
		}
		return "", fmt.Errorf("read configuration: %w", err)
	}
	cfg, err := config.Load(configFile)
	if err != nil {
		return "", err
	}
	switch cfg.Raw("sqlFile").(type) {
	case string, float64:
		if path := cfg.String(config.SqlFile); path != "" {
			return path, nil
		}
	}
	return defaultSQLiteFile, nil
}

func initSQLite(ctx context.Context, path string) error {
	if _, err := os.Lstat(path); err == nil {
		return fmt.Errorf("%q already exists. Choose a new SQLite file", path)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	schema, err := os.ReadFile(initSQLiteSchema)
	if err != nil {
		return fmt.Errorf("read %s from the server distribution: %w", initSQLiteSchema, err)
	}

	temp, err := os.CreateTemp(filepath.Dir(path), ".otz-init-*.sqlite")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(temp.Name()) }()
	if err := importSQLite(ctx, temp.Name(), schema); err != nil {
		return fmt.Errorf("import %s: %w", initSQLiteSchema, errors.Join(err, temp.Close()))
	}
	if err := errors.Join(temp.Sync(), temp.Close()); err != nil {
		return fmt.Errorf("sync SQLite database %q: %w", path, err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// Publish the completed database without racing another creator of path.
	if err := publishFileExclusive(temp.Name(), path); err != nil {
		if errors.Is(err, os.ErrExist) {
			return fmt.Errorf("%q already exists. Choose a new SQLite file", path)
		}
		return fmt.Errorf("publish SQLite database %q: %w", path, err)
	}
	return nil
}

func importSQLite(ctx context.Context, path string, schema []byte) (err error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	pool, err := sql.Open("sqlite", "file:"+escapeSQLitePath(abs)+"?mode=rw")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, pool.Close()) }()
	pool.SetMaxOpenConns(1)
	_, err = pool.ExecContext(ctx, string(schema))
	return err
}
