// SPDX-License-Identifier: GPL-3.0-or-later

package items

import (
	"errors"
	"fmt"
	"io/fs"

	"github.com/bitebait/otz/internal/otb"
	"github.com/bitebait/otz/internal/tools"
)

// Finding describes a datapack diagnostic. Line 0 and offset -1 indicate unknown positions.
type Finding struct {
	Code, Path, Detail string
	Line               int
	Offset             int64
	Fatal              bool
}

// Inspection carries the catalog usable by the caller and the problems found while reading it.
type Inspection struct {
	Catalog  *Catalog
	Findings []Finding
	OTBOnly  bool
}

// Inspect reads each item resource independently and returns the catalog that boot could use.
func Inspect(otbPath, xmlPath string, opt Options) Inspection {
	c := newCatalog(opt)
	l := &loader{c: c, st: c.cur.Load(), opt: opt, scratch: c.scratch}
	var result Inspection
	if err := l.loadFromOtb(otbPath); err != nil {
		result.findError("items.otb", otbPath, 0, err, true)
		result.add("items.catalog_unavailable", otbPath, 0, "Item ID checks need a readable OTB catalog.")
	} else {
		result.Catalog = c
		if opt.SkipItemsVersion && c.version.Major == 3 && c.version.Minor != ClientVersion860 {
			result.add("items.otb_version_ignored", otbPath, 0, fmt.Sprintf("Accepted OTB client version %d because version checking is disabled.", c.version.Minor))
		}
	}
	result.takeWarnings("items.otb_warning", otbPath, l)

	palettePath := l.randomizationPath(xmlPath)
	itemRoot := result.readXML(xmlPath, "items", "items.xml")
	paletteRoot := result.readXML(palettePath, "randomization", "items.randomization")
	apply := result.Catalog != nil && itemRoot != nil && paletteRoot != nil
	if itemRoot != nil {
		result.checkItemReferences(xmlPath, itemRoot, apply)
	}
	if paletteRoot != nil {
		result.checkPaletteReferences(palettePath, paletteRoot)
	}

	if apply {
		l.loadItemNodes(itemRoot)
		result.takeWarnings("items.xml_warning", xmlPath, l)
		l.loadRandomization(paletteRoot)
		result.takeWarnings("items.randomization_warning", palettePath, l)
	} else if result.Catalog != nil {
		result.OTBOnly = true
		result.add("items.otb_only", otbPath, 0, "Using the OTB catalog without item XML or randomization.")
	}
	if result.Catalog != nil {
		l.st.index()
	}
	return result
}

func (r *Inspection) readXML(path, rootName, code string) *tools.XMLNode {
	doc, err := tools.ParseXMLFile(path)
	if err != nil {
		r.findError(code, path, 0, err, r.Catalog == nil)
		return nil
	}
	if err := checkXMLRoot(doc, rootName); err != nil {
		detail := fmt.Sprintf("Expected <%s>, found <%s>.", rootName, doc.Root.Name)
		r.Findings = append(r.Findings, Finding{Code: code, Path: path, Line: doc.Root.Line, Offset: -1, Detail: detail, Fatal: r.Catalog == nil})
		return nil
	}
	return doc.Root
}

func (r *Inspection) findError(code, path string, line int, err error, fatal bool) {
	f := Finding{Code: code, Path: path, Line: line, Offset: -1, Detail: err.Error(), Fatal: fatal}
	var itemErr *FormatError
	var binaryErr *otb.Error
	var xmlErr *tools.XMLError
	var pathErr *fs.PathError
	switch {
	case errors.As(err, &itemErr):
		f.Offset, f.Detail = int64(itemErr.Offset), itemErr.Reason
	case errors.As(err, &binaryErr):
		f.Offset, f.Detail = binaryErr.Offset, binaryErr.Code.String()
		if errors.As(binaryErr.Err, &pathErr) {
			f.Detail += ": " + pathErr.Err.Error()
		} else if binaryErr.Err != nil {
			f.Detail += ": " + binaryErr.Err.Error()
		}
	case errors.As(err, &xmlErr):
		f.Line, f.Detail = xmlErr.Line, xmlErr.Msg
	case errors.As(err, &pathErr):
		f.Detail = pathErr.Err.Error()
	}
	r.Findings = append(r.Findings, f)
}

func (r *Inspection) takeWarnings(code, path string, l *loader) {
	for _, warning := range l.warnings {
		r.add(code, path, 0, warning.Msg)
	}
	l.warnings = nil
}

func (r *Inspection) add(code, path string, line int, detail string) {
	r.Findings = append(r.Findings, Finding{Code: code, Path: path, Line: line, Offset: -1, Detail: detail})
}

func (r *Inspection) checkItemReferences(path string, root *tools.XMLNode, apply bool) {
	for _, node := range root.Children {
		if node.Name != "item" {
			continue
		}
		warning := visitItemRanges(node, func(first, last int32) {
			r.checkRange("items.xml_id", path, node.Line, first, last, true)
		})
		if warning != "" && !apply {
			r.add("items.xml_warning", path, node.Line, warning)
		}
	}
}

func (r *Inspection) checkPaletteReferences(path string, root *tools.XMLNode) {
	for _, node := range root.Children {
		if node.Name != "palette" {
			continue
		}
		choices, ok := randomizationChoices(node)
		if !ok {
			continue
		}
		if first, last, ok := randomizationTargets(node); ok {
			r.checkRange("items.randomization_id", path, node.Line, first, last, false)
		}
		if len(choices) > 1 && choices[0] < choices[1] {
			r.checkRange("items.randomization_choice", path, node.Line, choices[0], choices[1], false)
		}
	}
}

func (r *Inspection) checkRange(code, path string, line int, first, last int32, allowXMLItems bool) {
	if r.Catalog == nil {
		return
	}
	for id := first; ; id++ {
		_, xmlItem := lowXMLItemID(uint32(id))
		if !(allowXMLItems && xmlItem) && (id <= 0 || r.Catalog.Element(uint32(id)) == nil) {
			r.add(code, path, line, fmt.Sprintf("Item range %d to %d refers to ID %d, which is missing from the OTB catalog.", first, last, id))
			return
		}
		if id == last {
			return
		}
	}
}
