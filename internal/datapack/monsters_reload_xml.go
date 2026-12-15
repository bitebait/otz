// SPDX-License-Identifier: GPL-3.0-or-later

package datapack

import (
	"context"
	"io/fs"
	"path/filepath"
	"sync"

	"github.com/bitebait/otz/internal/tools"
)

type xmlReadResult struct {
	doc *tools.XMLDoc
	err error
}

type xmlReadCache map[string]xmlReadResult

func (cache xmlReadCache) read(path string, load XMLLoader) (*tools.XMLDoc, error) {
	key := filepath.Clean(path)
	result, ok := cache[key]
	if !ok {
		result.doc, result.err = load.Read(path)
		cache[key] = result
	}
	return result.doc, result.err
}

// CacheXMLLoader reads each path at most once, retaining read-only documents and errors.
// Use a new cache for each reload.
func CacheXMLLoader(read XMLLoader) XMLLoader {
	cache := make(xmlReadCache)
	var mu sync.Mutex
	return func(path string) (*tools.XMLDoc, error) {
		mu.Lock()
		defer mu.Unlock()
		return cache.read(path, read)
	}
}

// PrepareMonsterReloadXML reads a monster index and its definitions into an immutable loader.
// An index failure aborts preparation. Definition failures are replayed by the returned loader.
func PrepareMonsterReloadXML(ctx context.Context, path string, read XMLLoader) (XMLLoader, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	cache := make(xmlReadCache)
	load := func(path string) (*tools.XMLDoc, error) {
		return cache.read(path, read)
	}
	w := warner{xml: load}
	err := w.walkMonsterIndex(path, func(file, _ string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		_, _ = load(file)
		return nil
	})
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}
	if err != nil {
		return nil, err
	}

	return func(path string) (*tools.XMLDoc, error) {
		result, ok := cache[filepath.Clean(path)]
		if !ok {
			return nil, &fs.PathError{Op: "read", Path: path, Err: fs.ErrNotExist}
		}
		return result.doc, result.err
	}, nil
}
