// SPDX-License-Identifier: GPL-3.0-or-later

package datapack

import (
	"fmt"

	"github.com/bitebait/otz/internal/tools"
)

// Warning carries a diagnostic emitted while loading a datapack.
type Warning struct{ Msg string }

// String returns the diagnostic as it should appear in the load log.
func (w Warning) String() string { return w.Msg }

// XMLLoader supplies read-only documents. Its zero value reads from disk.
type XMLLoader func(string) (*tools.XMLDoc, error)

// Read parses a document using the supplied loader or the standard file parser when no loader is supplied.
func (load XMLLoader) Read(path string) (*tools.XMLDoc, error) {
	if load != nil {
		return load(path)
	}
	return tools.ParseXMLFile(path)
}

type warner struct {
	list []Warning
	xml  XMLLoader
}

func (w *warner) warn(format string, a ...any) {
	w.list = append(w.list, Warning{Msg: fmt.Sprintf(format, a...)})
}

func (w *warner) openDoc(path, cannot, malformed, root string) (*tools.XMLNode, error) {
	doc, err := w.xml.Read(path)
	if err != nil {
		w.warn("%s", cannot)
		w.warn("%s", tools.LastXMLError(err))
		return nil, err
	}
	if doc.Root.Name != root {
		w.warn("%s", malformed)
		return nil, fmt.Errorf("%s: %s", path, malformed)
	}
	return doc.Root, nil
}
