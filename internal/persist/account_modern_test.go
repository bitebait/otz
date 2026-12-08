// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/db"
)

func modernConfig(t *testing.T, legacyType string, upgrade bool) *config.Config {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.lua")
	data := fmt.Sprintf("encryptionType='bcrypt'\nbcryptLegacyType=%q\nbcryptUpgradeOnLogin=%t\n", legacyType, upgrade)
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

const modernFixture = "$2y$04$abcdefghijklmnopqrstuutGiHpDfhHNI2kjB7ZTiSccjf4BBvoqy"

type authRaceSource struct {
	db.Source
	beforeBegin func()
	failCommit  bool
}

func (s *authRaceSource) NewScope() db.Scope {
	if s.beforeBegin != nil {
		s.beforeBegin()
	}
	return authRaceScope{s.Source.NewScope(), s.failCommit}
}

type authRaceScope struct {
	db.Scope
	failCommit bool
}

func (s authRaceScope) Begin() (db.Tx, error) {
	tx, err := s.Scope.Begin()
	if err == nil && s.failCommit {
		return authCommitFailure{tx}, nil
	}
	return tx, err
}

type authCommitFailure struct{ db.Tx }

func (authCommitFailure) Commit() error { return errors.New("injected commit failure") }
