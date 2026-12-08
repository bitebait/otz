// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"os"
	"strings"

	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/tools"
)

func modFiles(dir string) ([]string, error) {
	f, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	entries, err := f.ReadDir(-1)
	if err != nil {
		return nil, err
	}
	files := make([]string, 0, len(entries))
	for _, e := range entries {
		name := e.Name()
		isDir := e.IsDir()
		if e.Type()&os.ModeSymlink != 0 {
			if st, err := os.Stat(dir + name); err == nil {
				isDir = st.IsDir()
			}
		}
		if !isDir || (len(name) > 4 && strings.HasSuffix(name, ".xml")) {
			files = append(files, name)
		}
	}
	return files, nil
}

// ApplyModItems replays catalog overrides for preflight without running scripts.
func ApplyModItems(dir string, catalog *items.Catalog) error {
	files, err := modFiles(dir)
	if err != nil {
		return err
	}
	for _, file := range files {
		doc, err := tools.ParseXMLFile(dir + file)
		if err != nil || doc.Root.Name != "mod" {
			continue
		}
		_, named := doc.Root.ReadString("name")
		enabled, _ := doc.Root.ReadString("enabled")
		if !named || !tools.BooleanString(enabled) {
			continue
		}
		for _, node := range doc.Root.Children {
			if node.Name == "item" {
				if id, ok := node.ReadInteger("id"); ok {
					catalog.ParseModItem(node, uint32(id))
				}
			}
		}
	}
	return nil
}
