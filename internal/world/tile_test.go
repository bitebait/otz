// SPDX-License-Identifier: GPL-3.0-or-later

package world_test

import (
	"fmt"
	"io"
	"slices"
	"testing"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/luavm"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/script"
	"github.com/bitebait/otz/internal/tools"
	"github.com/bitebait/otz/internal/world"
	lua "github.com/yuin/gopher-lua"
)

func TestRealTileMoveEvents(t *testing.T) {
	cat := realCatalog(t)
	g := world.NewGame(cat, nil)
	origin, dest := position.New(110, 105, 7), position.New(111, 105, 7)
	create := func(id uint16, at position.Position) *world.Item {
		t.Helper()
		it, result := g.CreateItemAt(id, 1, at)
		if result != world.CreateItemPlaced || it == nil {
			t.Fatalf("create %d at %v: %v", id, at, result)
		}
		return it
	}
	create(103, origin)
	create(103, dest)
	create(2160, origin)
	create(2160, dest)
	sword := create(2376, origin)

	m := script.NewScriptManager(&script.Deps{
		DataDir: referenceData, Stack: luavm.NewEnvStack(io.Discard), Items: cat, Host: moveTraceHost{},
	})
	for _, in := range []*luavm.Interface{m.Weapons.Interface(), m.Spells.Interface(), m.Actions.Interface(),
		m.TalkActions.Interface(), m.MoveEvents.Interface(), m.CreatureEvents.Interface(), m.GlobalEvents.Interface()} {
		t.Cleanup(in.Close)
	}
	g.Scripts = script.NewHooks(m)
	var trace []string
	state := m.MoveEvents.Interface().State()
	state.SetGlobal("trace", state.NewFunction(func(l *lua.LState) int {
		trace = append(trace, fmt.Sprintf("%s:%d:%d@%d", l.CheckString(1), l.CheckInt(2), l.CheckInt(3), l.CheckInt(4)))
		return 0
	}))
	register := func(event, selector, label string) {
		t.Helper()
		const body = `<movevent type="%s" %s event="buffer"><![CDATA[
			trace("%s", moveItem.itemid, tileItem.itemid, position.x); _result = true
		]]></movevent>`
		doc, err := tools.ParseXML("movements.xml", []byte(fmt.Sprintf(body, event, selector, label)))
		if err != nil || !m.MoveEvents.ParseEventNode(doc.Root, referenceData+"movements/scripts/", false) {
			t.Fatalf("registrar %s: %v", label, err)
		}
	}
	for _, event := range []string{"removeitem", "additem"} {
		for _, id := range []uint16{2376, 2160, 2152} {
			register(event, fmt.Sprintf(`itemid="%d" tileitem="1"`, id), event+" tile")
		}
		register(event, `itemid="2376"`, event+" espada")
	}
	register("removeitem", `pos="110,105,7"`, "removeitem pos")
	register("additem", `pos="111,105,7"`, "additem pos")

	create(2148, origin) // Fill the cache with the fixed item and sword.
	create(2152, origin) // Appended to the cache despite being the first down item.
	trace = nil
	if rv := g.TeleportThing(nil, sword, dest, false, false); rv != enums.RET_NOERROR {
		t.Fatalf("movimento: %d", rv)
	}
	want := []string{
		"removeitem pos:2376:0@110", "removeitem espada:2376:0@110",
		"removeitem tile:2376:2160@110", "removeitem tile:2376:2152@110",
		"additem pos:2376:0@111", "additem espada:2376:0@111", "additem tile:2376:2160@111",
	}
	if !slices.Equal(trace, want) {
		t.Fatalf("tile events:\n got %q\n expected %q", trace, want)
	}
}
