// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/bitebait/otz/internal/config"
)

type preflightPathFinding struct {
	path, level, detail string
}

func (r *preflightReport) paths(cfg *config.Config, engine string) (map[string]error, error) {
	data := cfg.String(config.DataDirectory)
	var findings []preflightPathFinding
	add := func(path, level, detail string) {
		findings = append(findings, preflightPathFinding{filepath.ToSlash(path), level, detail})
	}
	checkRead := func(path string, dir bool, description string) error {
		err := preflightReadPath(path, dir)
		if err != nil {
			detail := "cannot read " + description
			if !dir {
				detail += r.suggestCase(data, path, err)
			}
			add(path, "ERROR", detail)
		}
		return err
	}
	badRoots := make(map[string]error)
	dataErr := checkRead(data, true, "data directory")
	if dataErr != nil {
		badRoots[filepath.Clean(data)] = dataErr
	} else {
		checkRead(data+"items/items.otb", false, "items OTB")
		checkRead(data+"items/items.xml", false, "items XML")
	}
	if err := checkRead(preflightModsDir, true, "mods directory"); err != nil {
		badRoots[filepath.Clean(preflightModsDir)] = err
	}
	mapPath, fromData := preflightMapPath(cfg)
	if !fromData || dataErr == nil {
		checkRead(mapPath, false, "map")
	}

	logs := cfg.String(config.LogsDirectory)
	logDirErr := preflightWritableDir(logs, true)
	if logDirErr != nil {
		add(logs, "WARN", "cannot establish write access to log directory")
	} else {
		for _, path := range []string{logs + "admin.log", logs + "client_assertions.log"} {
			if err := preflightWritableFile(path, true); err != nil {
				add(path, "WARN", "cannot establish write access to log file")
			}
		}
	}
	if out := cfg.String(config.OutputLog); len(out) >= 3 {
		if out[0] != '/' && out[1] != ':' {
			out = logs + out
		}
		dir := filepath.Dir(out)
		if dir != filepath.Clean(logs) || logDirErr == nil {
			if err := preflightWritableFile(out, true); err != nil ||
				(dir != filepath.Clean(logs) && preflightWritableDir(dir, false) != nil) {
				add(out, "WARN", "cannot establish write access to output log")
			}
		}
	}

	var sqliteErr error
	if engine == "sqlite" {
		file := cfg.String(config.SqlFile)
		sqliteErr = preflightReadPath(file, false)
		checkWrite := func(path string, err error) {
			if err == nil {
				return
			}
			level := "WARN"
			if errors.Is(err, fs.ErrPermission) || errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrInvalid) || errors.Is(err, syscall.EROFS) {
				level = "ERROR"
			}
			add(path, level, "cannot establish write access required by SQLite")
		}
		if sqliteErr == nil {
			checkWrite(file, preflightWritableFile(file, false))
			for _, suffix := range []string{"-journal", "-wal", "-shm"} {
				path := file + suffix
				checkWrite(path, preflightWritableFile(path, true))
			}
		}
		if !errors.Is(sqliteErr, fs.ErrNotExist) {
			dir := filepath.Dir(file)
			checkWrite(dir, preflightWritableDir(dir, false))
		}
	}

	slices.SortStableFunc(findings, func(a, b preflightPathFinding) int {
		return strings.Compare(a.path, b.path)
	})
	for _, f := range findings {
		r.add(checkPaths, f.level, f.path+": "+f.detail)
	}
	return badRoots, sqliteErr
}

func preflightMapPath(cfg *config.Config) (path string, fromData bool) {
	path = "world/" + cfg.String(config.MapName)
	if _, err := os.Stat(path); err == nil {
		return path, false
	}
	return cfg.String(config.DataDirectory) + path, true
}

func preflightReadPath(path string, dir bool) error {
	st, err := os.Stat(path)
	if err != nil {
		return err
	}
	if dir && !st.IsDir() || !dir && !st.Mode().IsRegular() {
		return fs.ErrInvalid
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	if dir {
		if _, err := f.Readdirnames(1); err != nil && err != io.EOF {
			return err
		}
	}
	return nil
}

func preflightWritableFile(path string, optional bool) error {
	st, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) && optional {
		return nil
	}
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() {
		return fs.ErrInvalid
	}
	f, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	return f.Close()
}

func preflightWritableDir(path string, creatable bool) error {
	path = filepath.Clean(path)
	target := path
	for {
		st, err := os.Stat(path)
		if err == nil {
			if !st.IsDir() {
				return fs.ErrInvalid
			}
			return preflightDirAccess(path, path != target)
		}
		parent := filepath.Dir(path)
		if !creatable || !errors.Is(err, fs.ErrNotExist) || parent == path {
			return err
		}
		path = parent
	}
}
