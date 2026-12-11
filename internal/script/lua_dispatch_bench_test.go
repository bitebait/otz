// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"bytes"
	"fmt"
	"os"
	"testing"

	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/luavm"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/tools"
	"github.com/bitebait/otz/internal/world"
)

func BenchmarkLuaDispatch(b *testing.B) {
	var log bytes.Buffer
	dir := b.TempDir() + "/"
	if err := os.Mkdir(dir+"lib", 0o755); err != nil {
		b.Fatal(err)
	}
	host := newFakeHost(new(items.Catalog))
	player := host.add(newFakePlayer(0x10000001, "Tester", testPos))
	player.level, player.storage[10], player.storage[1000] = 50, "42", "42"
	deps := &Deps{DataDir: dir, Stack: luavm.NewEnvStack(&log)}
	setTestPorts(deps, host)
	manager := NewScriptRuntime(deps)
	manager.CreatureEvents = NewCreatureEvents(deps)
	manager.TalkActions = NewTalkActions(deps)
	manager.MoveEvents = NewMoveEvents(deps)
	b.Cleanup(manager.CreatureEvents.Close)
	b.Cleanup(manager.TalkActions.Close)
	b.Cleanup(manager.MoveEvents.Interface().Close)
	hooks := NewHooks(manager)

	register := func(xml string, parse func(*tools.XMLNode, string, bool) bool) {
		b.Helper()
		doc, err := tools.ParseXML("bench.xml", []byte(xml))
		if err != nil {
			b.Fatal(err)
		}
		if !parse(doc.Root, "", false) {
			b.Fatalf("register callback: %s", &log)
		}
	}
	register(`<event name="think" type="think" event="script"><![CDATA[
		assert(cid == 268435457 and interval == 1000)
		return true
	]]></event>`, manager.CreatureEvents.ParseEventNode)
	register(`<event name="apis" type="think" event="script"><![CDATA[
		local pos = getThingPosition(cid)
		assert(pos.x == 100 and pos.z == 7 and isCreature(cid) and
		       getPlayerLevel(cid) == 50 and getCreatureStorage(cid, 10) == 42)
		return true
	]]></event>`, manager.CreatureEvents.ParseEventNode)
	register(`<event name="getStorage" type="think" event="script"><![CDATA[
		assert(getCreatureStorage(cid, 1000) == 42)
		return true
	]]></event>`, manager.CreatureEvents.ParseEventNode)
	register(`<event name="setStorage" type="think" event="script"><![CDATA[
		assert(doCreatureSetStorage(cid, 1000, "42"))
		return true
	]]></event>`, manager.CreatureEvents.ParseEventNode)
	register(`<movevent type="stepin" pos="101,100,7" event="script"><![CDATA[
		return cid == 268435457 and item.uid == 0 and position.x == 0 and
		       lastPosition.x == 0 and fromPosition.x == 100 and toPosition.x == 101
	]]></movevent>`, manager.MoveEvents.ParseEventNode)
	for i := 0; i < 64; i++ {
		register(fmt.Sprintf(`<talkaction words="!Cmd%02d" sensitive="no" event="script"><![CDATA[
			return cid == 268435457 and param == "hello" and channel == 1
		]]></talkaction>`, i), manager.TalkActions.ParseEventNode)
	}
	fromPos, toPos := testPos, position.New(testPos.X+1, testPos.Y, testPos.Z)
	for _, pos := range []position.Position{fromPos, toPos} {
		if err := host.g.LoadTile(pos, 0, 0, nil); err != nil {
			b.Fatal(err)
		}
	}
	from, to := host.Tile(fromPos), host.Tile(toPos)
	actor := new(world.Creature)

	for _, name := range []string{"think", "apis", "getStorage", "setStorage"} {
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			player.events = []string{name}
			hooks.OnThink(actor, 1000)
			if log.Len() != 0 {
				b.Fatal(&log)
			}
			for b.Loop() {
				hooks.OnThink(actor, 1000)
			}
			if log.Len() != 0 {
				b.Fatal(&log)
			}
		})
	}
	b.Run("stepIn", func(b *testing.B) {
		for b.Loop() {
			if hooks.OnCreatureMove(nil, actor, from, to, true) != 1 {
				b.Fatalf("onStepIn failed: %s", &log)
			}
		}
	})
	b.Run("say", func(b *testing.B) {
		for b.Loop() {
			if !hooks.OnTalkAction(nil, 1, "!CMD47 hello", false) {
				b.Fatalf("onSay failed: %s", &log)
			}
		}
	})
}
