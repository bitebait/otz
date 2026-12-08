// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"testing"

	lua "github.com/yuin/gopher-lua"
)

func TestTradeEvents(t *testing.T) {
	w, _, _, _, p, q := newNPCFixture(t)
	w.p.events = []string{"RequestFn", "RequestBuffer", "AcceptFn", "AcceptBuffer"}
	w.writeCreatureXML(t, `<creaturescripts>
	<event type="traderequest" name="RequestFn" event="script"><![CDATA[
		function onTradeRequest(cid, target, item, ...)
			assert(cid == 268435457 and target == 268435458 and item.itemid == 2148 and select("#", ...) == 0)
			request = "f"
			return false
		end
	]]></event>
	<event type="traderequest" name="RequestBuffer" event="buffer"><![CDATA[
		assert(cid == 268435457 and target == 268435458 and item.itemid == 2148)
		request = request .. "b"
	]]></event>
	<event type="tradeaccept" name="AcceptFn" event="script"><![CDATA[
		function onTradeAccept(cid, target, item, other)
			assert(cid == 268435457 and target == 268435458 and item.itemid == 2148 and other.itemid == 2160)
			accept = "f"
			return false
		end
	]]></event>
	<event type="tradeaccept" name="AcceptBuffer" event="buffer"><![CDATA[
		assert(cid == 268435457 and target == 268435458 and item.itemid == 2148 and targetItem == nil)
		accept = accept .. "b"
	]]></event>
</creaturescripts>`)
	item, other := w.host.g.CreateItem(2148, 2), w.host.g.CreateItem(2160, 4)
	if w.hooks.OnTradeRequest(p, q, item) || w.hooks.OnTradeAccept(p, q, item, other) {
		t.Fatal("veto did not propagate")
	}
	vm := creatureState(w)
	if vm.GetGlobal("request") != lua.LString("fb") || vm.GetGlobal("accept") != lua.LString("fb") {
		t.Fatalf("trade events: %v %v\n%s", vm.GetGlobal("request"), vm.GetGlobal("accept"), w.log.String())
	}
	w.p.events = nil
	if !w.hooks.OnTradeRequest(p, q, item) || !w.hooks.OnTradeAccept(p, q, item, other) {
		t.Fatal("trade without events was vetoed")
	}
}
