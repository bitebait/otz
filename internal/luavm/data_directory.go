// SPDX-License-Identifier: GPL-3.0-or-later

package luavm

import (
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
)

// LoadDataDirectory runs regular Lua files inside the configured data directory.
func (in *Interface) LoadDataDirectory(dataDir, dir string, recursive bool) bool {
	in.assertOwner("LoadDataDirectory")
	dir = strings.ReplaceAll(dir, "\\", "/")
	if dataDir == "" || dir == "" || strings.ContainsRune(dir, '\x00') {
		return false
	}
	for part := range strings.SplitSeq(dir, "/") {
		if part == ".." {
			return false
		}
	}
	dataDir = filepath.Clean(dataDir)
	local := filepath.FromSlash(dir)
	if strings.ContainsRune(strings.TrimPrefix(local, filepath.VolumeName(local)), ':') {
		return false
	}
	local = filepath.Clean(local)
	relative, err := filepath.Rel(dataDir, local)
	switch {
	case dataDir != "." && err == nil && filepath.IsLocal(relative):
		dir = filepath.ToSlash(relative)
	case !filepath.IsLocal(local):
		return false
	default:
		dir = filepath.ToSlash(local)
		switch {
		case dir == "data":
			dir = "."
		case strings.HasPrefix(dir, "data/"):
			dir = strings.TrimPrefix(dir, "data/")
		case dataDir != ".":
			// A partial configured prefix must not fall back to a child path.
			prefix, candidate := filepath.ToSlash(dataDir), dir
			if runtime.GOOS == "windows" {
				prefix, candidate = strings.ToLower(prefix), strings.ToLower(candidate)
			}
			if strings.HasPrefix(candidate, prefix) {
				return false
			}
		}
	}
	info, err := os.Stat(dataDir)
	if err != nil || !info.IsDir() {
		return false
	}
	root, err := os.OpenRoot(dataDir)
	if err != nil {
		return false
	}
	defer root.Close()

	prefix := "."
	for part := range strings.SplitSeq(dir, "/") {
		prefix = path.Join(prefix, part)
		info, err := root.Lstat(filepath.FromSlash(prefix))
		if err != nil || !info.IsDir() {
			return false
		}
	}
	return in.loadDataDirectory(root, dir, recursive)
}

func (in *Interface) loadDataDirectory(root *os.Root, dir string, recursive bool) bool {
	entries, err := fs.ReadDir(root.FS(), dir)
	if err != nil {
		return false
	}
	var subdirs []string
	for _, entry := range entries {
		name := entry.Name()
		file := path.Join(dir, name)
		mode := entry.Type()
		// Windows reports junctions as irregular entries.
		if mode&(fs.ModeSymlink|fs.ModeIrregular) != 0 {
			return false
		}
		if entry.IsDir() {
			if recursive {
				subdirs = append(subdirs, file)
			}
			continue
		}
		if !mode.IsRegular() || len(name) <= len(".lua") || path.Ext(name) != ".lua" {
			continue
		}
		local := filepath.FromSlash(file)
		display := filepath.Join(root.Name(), local)
		data, err := readChunk(local, display, root.ReadFile)
		if err != nil {
			return in.fileLoadError(err)
		}
		if !in.LoadChunkWith(display, data, nil) {
			return false
		}
	}
	for _, subdir := range subdirs {
		if !in.loadDataDirectory(root, subdir, true) {
			return false
		}
	}
	return true
}
