// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	lua "github.com/yuin/gopher-lua"
	"github.com/yuin/gopher-lua/parse"

	"github.com/bitebait/otz/internal/luavm"
	"github.com/bitebait/otz/internal/tools"
)

// CheckLuaSyntax compiles shared libraries and scripts registered by the datapack
// without creating a Lua state or running any code. An empty modsDir skips mods.
func CheckLuaSyntax(dataDir, modsDir string) []error {
	check := luaSyntaxCheck{seen: make(map[string]bool)}
	check.directory(filepath.Join(dataDir, "lib"), ".lua", func(path string) {
		check.file(path, path, 1)
	})

	for _, system := range [...]string{"weapons", "spells", "actions", "talkactions", "movements", "creaturescripts", "globalevents"} {
		dir := filepath.Join(dataDir, system)
		path := filepath.Join(dir, system+".xml")
		if root := check.xml(path, system, true); root != nil {
			check.events(path, root, filepath.Join(dir, "scripts"))
		}
	}

	npcDir := filepath.Join(dataDir, "npc")
	check.directory(npcDir, ".xml", func(path string) {
		check.npc(path, npcDir, modsDir, "")
	})
	check.raids(filepath.Join(dataDir, "raids"))
	index := filepath.Join(dataDir, "monster", "monsters.xml")
	if root := check.xml(index, "monsters", true); root != nil {
		for _, node := range root.Children {
			check.monster(node, filepath.Dir(index), dataDir)
		}
	}

	if modsDir != "" {
		check.directory(modsDir, ".xml", func(path string) {
			check.mod(path, dataDir, modsDir)
		})
		check.directory(filepath.Join(modsDir, "npc"), ".xml", func(path string) {
			check.npc(path, npcDir, modsDir, "npc")
		})
	}
	return check.errs
}

type luaSyntaxCheck struct {
	seen map[string]bool
	errs []error
}

func (c *luaSyntaxCheck) directory(dir, ext string, visit func(string)) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	if err != nil {
		c.errs = append(c.errs, err)
		return
	}
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ext) {
			visit(filepath.Join(dir, entry.Name()))
		}
	}
}

func (c *luaSyntaxCheck) xml(path, element string, optional bool) *tools.XMLNode {
	doc, err := tools.ParseXMLFile(path)
	if optional && errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		var xmlErr *tools.XMLError
		if errors.As(err, &xmlErr) {
			c.errs = append(c.errs, fmt.Errorf("%s:%d: %s", path, max(1, xmlErr.Line), xmlErr.Msg))
		} else {
			c.errs = append(c.errs, err)
		}
		return nil
	}
	if element != "" && doc.Root.Name != element {
		c.errs = append(c.errs, fmt.Errorf("%s:%d: expected <%s>", path, doc.Root.Line, element))
		return nil
	}
	return doc.Root
}

func (c *luaSyntaxCheck) events(path string, root *tools.XMLNode, scriptsDir string) {
	for _, node := range root.Children {
		var system string
		switch tools.AsLowerCaseString(node.Name) {
		case "action":
			system = "actions"
		case "talkaction":
			system = "talkactions"
		case "movevent", "moveevent", "movement":
			system = "movements"
		case "event", "creaturevent", "creatureevent", "creaturescript":
			system = "creaturescripts"
		case "globalevent":
			system = "globalevents"
		case "rune", "instant", "conjure":
			system = "spells"
		case "melee", "distance", "ammunition", "ammo", "wand", "rod":
			system = "weapons"
		default:
			continue
		}
		if root.Name != "mod" && root.Name != system {
			continue
		}
		if mode, ok := node.ReadString("event"); ok {
			if tools.AsLowerCaseString(mode) == "script" {
				c.registered(path, node, scriptsDir, "value")
			}
		} else if name, ok := node.ReadString("script"); ok {
			if tools.AsLowerCaseString(name) == "cdata" {
				c.inline(path, node)
			} else {
				c.file(filepath.Join(scriptsDir, name), path, node.Line)
			}
		}
	}
}

func (c *luaSyntaxCheck) registered(path string, node *tools.XMLNode, dir, attr string) {
	if name, ok := node.ReadString(attr); ok {
		c.file(filepath.Join(dir, name), path, node.Line)
	} else {
		c.inline(path, node)
	}
}

func (c *luaSyntaxCheck) inline(path string, node *tools.XMLNode) {
	var source string
	line := node.Line
	for _, child := range node.Children {
		if tools.ParseContentString([]*tools.XMLNode{child}, &source) {
			line = max(node.Line, child.Line-strings.Count(source, "\n"))
		}
	}
	if source != "" {
		c.compile(path, line, []byte(source))
	}
}

func (c *luaSyntaxCheck) npc(path, npcDir, modsDir, expectedRoot string) {
	if root := c.xml(path, expectedRoot, false); root != nil && root.Name == "npc" {
		name, _ := root.ReadString("script")
		if name == "" {
			return
		}
		scriptsDir := filepath.Join(npcDir, "scripts")
		name = strings.ReplaceAll(name, "|DATA|", filepath.ToSlash(scriptsDir))
		name = strings.ReplaceAll(name, "|MODS|", filepath.ToSlash(filepath.Join(modsDir, "npc")))
		if !strings.Contains(name, "/") {
			name = filepath.Join(scriptsDir, name)
		}
		c.file(name, path, root.Line)
	}
}

func (c *luaSyntaxCheck) monster(node *tools.XMLNode, dir, dataDir string) {
	name, ok := node.ReadString("file")
	_, named := node.ReadString("name")
	if node.Name != "monster" || !ok || !named {
		return
	}
	path := filepath.Join(dir, name)
	if root := c.xml(path, "monster", false); root != nil {
		for _, group := range root.Children {
			if group.Name != "attacks" && group.Name != "defenses" {
				continue
			}
			tag := strings.TrimSuffix(group.Name, "s")
			for _, spell := range group.Children {
				if name, ok := spell.ReadString("script"); spell.Name == tag && ok {
					c.file(filepath.Join(dataDir, "spells", "scripts", name), path, spell.Line)
				}
			}
		}
	}
}

func (c *luaSyntaxCheck) raids(dir string) {
	if root := c.xml(filepath.Join(dir, "raids.xml"), "raids", true); root != nil {
		for _, node := range root.Children {
			c.raid(node, dir, filepath.Join(dir, "scripts"))
		}
	}
}

func (c *luaSyntaxCheck) raid(node *tools.XMLNode, dir, scriptsDir string) {
	name, ok := node.ReadString("name")
	if node.Name != "raid" || !ok {
		return
	}
	file, ok := node.ReadString("file")
	if !ok {
		file = name + ".xml"
	}
	path := filepath.Join(dir, file)
	if root := c.xml(path, "raid", false); root != nil {
		for _, event := range root.Children {
			if event.Name == "script" {
				c.registered(path, event, scriptsDir, "file")
			}
		}
	}
}

func (c *luaSyntaxCheck) mod(path, dataDir, modsDir string) {
	root := c.xml(path, "mod", false)
	if root == nil {
		return
	}
	enabled, _ := root.ReadString("enabled")
	if _, named := root.ReadString("name"); !named || !tools.BooleanString(enabled) {
		return
	}
	c.events(path, root, filepath.Join(modsDir, "scripts"))
	for _, node := range root.Children {
		switch node.Name {
		case "raid":
			c.raid(node, filepath.Join(modsDir, "raids"), filepath.Join(dataDir, "raids", "scripts"))
		case "monster":
			c.monster(node, filepath.Join(modsDir, "monster"), dataDir)
		}
	}
}

func (c *luaSyntaxCheck) file(path, origin string, line int) {
	path = filepath.Clean(path)
	if c.seen[path] {
		return
	}
	c.seen[path] = true
	data, err := luavm.ReadChunk(path)
	if err != nil {
		c.errs = append(c.errs, fmt.Errorf("%s:%d: %w", origin, line, err))
		return
	}
	c.compile(path, 1, data)
}

func (c *luaSyntaxCheck) compile(path string, line int, source []byte) {
	chunk, err := parse.Parse(bytes.NewReader(source), path)
	if err == nil {
		_, err = lua.Compile(chunk, path)
	}
	var syntax *parse.Error
	var compile *lua.CompileError
	switch {
	case errors.As(err, &syntax):
		if syntax.Pos.Line == parse.EOF {
			c.errs = append(c.errs, fmt.Errorf("%s:%d: %s near <eof>", path, line+bytes.Count(source, []byte("\n")), syntax.Message))
		} else {
			c.errs = append(c.errs, fmt.Errorf("%s:%d: %s near %q", path, line+syntax.Pos.Line-1, syntax.Message, syntax.Token))
		}
	case errors.As(err, &compile):
		c.errs = append(c.errs, fmt.Errorf("%s:%d: %s", path, line+max(1, compile.Line)-1, compile.Message))
	case err != nil:
		c.errs = append(c.errs, fmt.Errorf("%s:%d: %w", path, line, err))
	}
}
