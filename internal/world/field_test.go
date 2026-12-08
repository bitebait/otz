// SPDX-License-Identifier: GPL-3.0-or-later

package world_test

import (
	"fmt"
	"io"
	"os"
	"testing"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/luavm"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/script"
	"github.com/bitebait/otz/internal/tools"
	"github.com/bitebait/otz/internal/world"
	lua "github.com/yuin/gopher-lua"
)

type fieldStepHost struct {
	script.Host
	game    *world.Game
	stepCID uint32
}

func (h *fieldStepHost) StepInField(id uint32, field *world.Item, purposeful bool) {
	h.stepCID = id
	h.game.StepInField(id, field, purposeful)
}

func (fieldStepHost) WrapCreature(c *world.Creature) script.Creature { return fieldStepPlayer{c: c} }

type fieldStepPlayer struct {
	script.Player
	c *world.Creature
}

func (p fieldStepPlayer) ID() uint32              { return p.c.ID() }
func (p fieldStepPlayer) IsRemoved() bool         { return p.c.IsRemoved() }
func (p fieldStepPlayer) LoggingOut() bool        { return p.c.LoggingOut() }
func (p fieldStepPlayer) AsPlayer() script.Player { return p }

const referenceRoot = "../../reference/3777"
const referenceData = referenceRoot + "/data/"

func realCatalog(t *testing.T) *items.Catalog {
	t.Helper()
	if _, err := os.Stat(referenceRoot); os.IsNotExist(err) {
		t.Skip("Reference directory is missing")
	} else if err != nil {
		t.Fatal(err)
	}
	cat, _, err := items.Load(referenceData+"items/items.otb", referenceData+"items/items.xml", items.Options{SkipItemsVersion: true})
	if err != nil {
		t.Fatal(err)
	}
	return cat
}

func TestFieldStepRemoveItemActor(t *testing.T) {
	const wall = uint16(enums.ITEM_MAGICWALL)
	cat := realCatalog(t)
	for _, tc := range []struct {
		name  string
		ghost bool
	}{{"passo comum", false}, {"ghost", true}} {
		t.Run(tc.name, func(t *testing.T) {
			g := world.NewGame(cat, nil)
			origin, dest := position.New(110, 105, 7), position.New(111, 105, 7)
			create := func(id uint16, at position.Position) *world.Item {
				t.Helper()
				item, result := g.CreateItemAt(id, 1, at)
				if result != world.CreateItemPlaced || item == nil {
					t.Fatalf("create %d in %v: %v", id, at, result)
				}
				return item
			}
			create(103, origin)
			create(103, dest)
			field := create(wall, dest)
			if !field.IsMagicField() || !field.IsBlocking() {
				t.Fatal("the test needs a blocking field")
			}
			walker := world.PlaceFieldTestWalker(t, g, origin, tc.ghost)
			if walker.ID() == 0 || walker.IsGhost() != tc.ghost {
				t.Fatal("invalid test player")
			}

			host := &fieldStepHost{game: g}
			m := script.NewScriptManager(&script.Deps{
				DataDir: referenceData, Stack: luavm.NewEnvStack(io.Discard), Items: cat, Host: host,
			})
			for _, in := range []*luavm.Interface{m.Weapons.Interface(), m.Spells.Interface(), m.Actions.Interface(),
				m.TalkActions.Interface(), m.MoveEvents.Interface(), m.CreatureEvents.Interface(), m.GlobalEvents.Interface()} {
				t.Cleanup(in.Close)
			}
			g.Scripts = script.NewHooks(m)
			var cids []uint32
			state := m.MoveEvents.Interface().State()
			state.SetGlobal("captureCID", state.NewFunction(func(l *lua.LState) int {
				cids = append(cids, uint32(l.CheckInt64(1)))
				return 0
			}))
			for _, event := range []string{
				fmt.Sprintf(`<movevent type="StepIn" itemid="%d" event="function" value="onStepInField"/>`, wall),
				fmt.Sprintf(`<movevent type="RemoveItem" itemid="%d" event="buffer"><![CDATA[captureCID(cid); _result = true]]></movevent>`, wall),
			} {
				doc, err := tools.ParseXML("movements.xml", []byte(event))
				if err != nil || !m.MoveEvents.ParseEventNode(doc.Root, referenceData+"movements/scripts/", false) {
					t.Fatalf("register %s: %v", event, err)
				}
			}
			// Forced movement crosses the barrier and still invokes the native StepIn hook.
			if rv := g.MoveCreature(walker, position.EAST, world.FLAG_NOLIMIT); rv != enums.RET_NOERROR || walker.Position() != dest {
				t.Fatalf("step to field: %v, position %v", rv, walker.Position())
			}
			if host.stepCID != walker.ID() {
				t.Fatalf("StepIn native received cid %d, expected %d", host.stepCID, walker.ID())
			}
			if tc.ghost {
				if field.IsRemoved() || field.ItemCount() != 1 || len(cids) != 0 {
					t.Errorf("ghost must preserve the field without removal event, cid=%v", cids)
				}
			} else if !field.IsRemoved() || len(cids) != 1 || cids[0] != walker.ID() {
				t.Errorf("onRemoveItem cid=%v, expected [%d], removed field=%t", cids, walker.ID(), field.IsRemoved())
			}
		})
	}
}
