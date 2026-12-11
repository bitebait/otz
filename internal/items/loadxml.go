// SPDX-License-Identifier: GPL-3.0-or-later

package items

import (
	"errors"
	"fmt"

	"github.com/bitebait/otz/internal/tools"
)

type loader struct {
	c        *Catalog
	st       *catalogState
	opt      Options
	warnings []Warning
	scratch  *ItemType
	// Mod parsing saves each published type before its first write, including reciprocal bed transforms.

	cow     map[int32]*ItemType
	gapCopy *ItemType // One scratch copy for all gaps during mod parsing.
}

func (l *loader) warn(msg string) { l.warnings = append(l.warnings, Warning{Msg: msg}) }

// Unknown IDs share a writable scratch type outside the catalog.

func (l *loader) mutable(id int32) *ItemType {
	if id >= 0 && int(id) < len(l.st.types) {
		if t := l.st.types[id]; t != nil {
			if l.cow != nil {
				if t == l.st.gap {
					if l.gapCopy == nil {
						cp := *t
						l.gapCopy = &cp
					}
					return l.gapCopy
				}
				if _, ok := l.cow[id]; !ok {
					l.cow[id] = t
					cp := *t // Field conditions are replaced as a whole by parseField.
					l.st.types[id] = &cp
					return &cp
				}
			}
			return t
		}
	}
	return l.scratch
}

// Load returns warnings in the original order, including on a fatal load error.
func Load(otbPath, xmlPath string, opt Options) (*Catalog, []Warning, error) {
	c := newCatalog(opt)
	l := &loader{c: c, st: c.cur.Load(), opt: opt, scratch: c.scratch}
	if err := l.loadFromOtb(otbPath); err != nil {
		return nil, l.warnings, fmt.Errorf("items: loading %s: %w", otbPath, err)
	}
	if err := l.loadFromXml(xmlPath); err != nil {
		return nil, l.warnings, fmt.Errorf("items: loading %s: %w", xmlPath, err)
	}
	l.st.index()
	return c, l.warnings, nil
}

// ErrMalformed indicates an unexpected items or randomization root.
var ErrMalformed = errors.New("malformed items file")

// ASCII already has the same representation in Latin-1.
func readItemXMLString(node *tools.XMLNode, name string) (string, bool) {
	value, ok := node.Prop(name)
	for i := 0; i < len(value); i++ {
		if value[i] >= 0x80 {
			return node.ReadString(name)
		}
	}
	return value, ok
}

func (l *loader) loadFromXml(xmlPath string) error {
	randPath := l.randomizationPath(xmlPath)
	itemDoc, err := tools.ParseXMLFile(xmlPath)
	paletteDoc, perr := tools.ParseXMLFile(randPath)
	if err != nil {
		l.warn("[Warning - Items::loadFromXml] Cannot load items file.")
		l.warn(err.Error())
		return err
	}
	if perr != nil {
		l.warn("[Warning - Items::loadFromXml] Cannot load randomization file.")
		l.warn(perr.Error())
		return perr
	}

	itemRoot, paletteRoot := itemDoc.Root, paletteDoc.Root
	if err := checkXMLRoot(itemDoc, "items"); err != nil {
		l.warn("[Warning - Items::loadFromXml] Malformed items file.")
		return err
	}
	if err := checkXMLRoot(paletteDoc, "randomization"); err != nil {
		l.warn("[Warning - Items::loadFromXml] Malformed randomization file.")
		return err
	}
	l.loadItemNodes(itemRoot)
	l.loadRandomization(paletteRoot)
	return nil
}

func (l *loader) randomizationPath(xmlPath string) string {
	if l.opt.RandomizationPath != "" {
		return l.opt.RandomizationPath
	}
	return defaultRandomizationPath(xmlPath)
}

func checkXMLRoot(doc *tools.XMLDoc, expected string) error {
	if doc.Root.Name != expected {
		return fmt.Errorf("%s: %w", doc.Path, ErrMalformed)
	}
	return nil
}

func (l *loader) loadItemNodes(itemRoot *tools.XMLNode) {
	for _, itemNode := range itemRoot.Children {
		if itemNode.Name != "item" {
			continue
		}
		warning := visitItemRanges(itemNode, func(first, last int32) {
			for id := first; ; id++ {
				l.parseItemNode(itemNode, uint32(id))
				if id == last {
					break
				}
			}
		})
		if warning != "" {
			l.warn("[Warning - Items::loadFromXml] " + warning)
		}
	}

	for _, it := range l.st.types {
		if it == nil {
			continue
		}
		if (it.TransformToFree != 0 || it.TransformUseTo[SexFemale] != 0 || it.TransformUseTo[SexMale] != 0) && it.Type != TypeBed {
			l.warn(fmt.Sprintf("[Warning - Items::loadFromXml] Item %d is not set as a bed-type.", it.ID))
		}
	}
}

func visitItemRanges(node *tools.XMLNode, visit func(first, last int32)) string {
	if id, ok := node.ReadInteger("id"); ok {
		visit(id, id)
		return ""
	}
	from, hasFrom := readItemXMLString(node, "fromid")
	to, hasTo := readItemXMLString(node, "toid")
	if !hasFrom || !hasTo {
		return "No itemid found"
	}
	starts := tools.VectorAtoi(tools.ExplodeString(from, ";"))
	ends := tools.VectorAtoi(tools.ExplodeString(to, ";"))
	if starts[0] == 0 || ends[0] == 0 || len(starts) != len(ends) {
		return fmt.Sprintf("Malformed entry (from: \"%s\", to: \"%s\")", from, to)
	}
	for i, start := range starts {
		visit(start, max(start, ends[i]))
	}
	return ""
}

func randomizationTargets(node *tools.XMLNode) (first, last int32, ok bool) {
	if id, ok := node.ReadInteger("itemid"); ok {
		return id, id, true
	}
	first, hasFirst := node.ReadInteger("fromid")
	last, hasLast := node.ReadInteger("toid")
	return first, max(first, last), hasFirst && hasLast
}

func lowXMLItemID(id uint32) (uint32, bool) {
	if id > 20000 && id < 20100 {
		return id - 20000, true
	}
	return id, false
}

func randomizationChoices(node *tools.XMLNode) (choices []int32, ok bool) {
	value, ok := readItemXMLString(node, "randomize")
	if !ok {
		return nil, false
	}
	return tools.VectorAtoi(tools.ExplodeString(value, ";")), true
}

func (l *loader) loadRandomization(root *tools.XMLNode) {
	var fromID, toID int32
	for _, node := range root.Children {
		switch node.Name {
		case "config":
			v, ok := node.ReadInteger("chance")
			if !ok {
				v, ok = node.ReadInteger("defaultChance")
			}
			if ok {
				if v > 100 {
					v = 100
					l.warn("[Warning - Items::loadFromXml] Randomize chance cannot be higher than 100.")
				}
				l.c.randomizationChance = uint8(v)
			}
		case "palette":
			itemList, ok := randomizationChoices(node)
			if !ok {
				continue
			}
			if len(itemList) > 1 {
				if itemList[0] < itemList[1] {
					fromID, toID = itemList[0], itemList[1]
				} else {
					l.warn("[Warning - Items::loadFromXml] Randomize min cannot be higher than max.")
				}
			}

			chance := int32(l.c.randomizationChance)
			if v, ok := node.ReadInteger("chance"); ok {
				if v > 100 {
					v = 100
					l.warn("[Warning: Items::loadRandomization] Randomize chance cannot be higher than 100.")
				}
				chance = v
			}

			if first, last, ok := randomizationTargets(node); ok {
				for id := first; ; id++ {
					l.parseRandomizationBlock(id, fromID, toID, chance)
					if id == last {
						break
					}
				}
			}
		}
	}
}

func (l *loader) parseRandomizationBlock(id, fromID, toID, chance int32) {
	key := int16(id)
	if _, ok := l.c.randomization[key]; ok {
		l.warn(fmt.Sprintf("[Warning - Items::parseRandomizationBlock] Duplicated item with id: %d", id))
		return
	}
	l.c.randomization[key] = RandomizationBlock{FromRange: fromID, ToRange: toID, Chance: chance}
}

func (l *loader) parseItemNode(itemNode *tools.XMLNode, id uint32) {
	if lowID, remapped := lowXMLItemID(id); remapped {
		id = lowID
		t := newItemType()
		t.ID = uint16(id)
		if l.cow != nil {
			if _, ok := l.cow[int32(id)]; !ok {
				var published *ItemType
				if int(id) < len(l.st.types) {
					published = l.st.types[id]
				}
				l.cow[int32(id)] = published
			}
		}
		l.st.set(t, uint32(t.ID))
	}

	it := l.mutable(int32(id))
	if it.Name != "" {
		if ov, ok := readItemXMLString(itemNode, "override"); !ok || !tools.BooleanString(ov) {
			l.warn(fmt.Sprintf("[Warning - Items::loadFromXml] Duplicate registered item with id %d", id))
		}
	}

	if v, ok := readItemXMLString(itemNode, "name"); ok {
		it.Name = v
	}
	if v, ok := readItemXMLString(itemNode, "article"); ok {
		it.Article = v
	}
	if v, ok := readItemXMLString(itemNode, "plural"); ok {
		it.PluralName = v
	}

	for _, an := range itemNode.Children {
		strValue, ok := readItemXMLString(an, "key")
		if !ok {
			continue
		}
		key := tools.AsLowerCaseString(strValue)
		l.applyXMLAttribute(it, itemNode, an, id, key, strValue)
	}

	if it.PluralName == "" && it.Name != "" {
		it.PluralName = it.Name
		if it.ShowCount {
			it.PluralName += "s"
		}
	}
}
