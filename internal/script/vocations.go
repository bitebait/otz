// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/tools"
)

func parseVocationString(names []string) string {
	str := ""
	if len(names) == 0 {
		return str
	}
	front, back := names[0], names[len(names)-1]
	for _, n := range names {
		if n != front {
			if n != back {
				str += ", "
			} else {
				str += " and "
			}
		}
		str += n
		str += "s"
	}
	return str
}

func (d *Deps) parseVocations(p *tools.XMLNode, vocMap map[int32]bool, names *[]string, prefix string) {
	vocations := d.Vocations
	if d.CurrentVocations != nil {
		if current := d.CurrentVocations(); current != nil {
			vocations = current
		}
	}
	if vocations == nil {
		return
	}
	for _, c := range p.Children {
		errStr, ok := vocations.ParseVocationNode(c, vocMap, names, func(m string) { d.log(m + "\n") })
		if !ok {
			d.log(prefix + errStr + "\n")
		}
	}
}

func (d *Deps) itemType(id int32) *items.ItemType {
	if d.Items == nil || id <= 0 || id > 0xFFFF {
		return nil
	}
	t := d.Items.Get(id)
	if t == nil || int32(t.ID) != id {
		return nil
	}
	return t
}
