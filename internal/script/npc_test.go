// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/world"
)

func TestNPCStateAccessOrder(t *testing.T) {
	w, _, npc, _, player, _ := newNPCFixture(t)
	runNPCProbe(t, w, npc, `
		function readStateOrder(mode)
			stateAccesses = ""
			local values = {
				price = "4294967297.8", amount = "-2.9", itemid = "2006", subtype = -1,
				ignore = false, ignorecapacity = false, ignoreequipped = 0, inbackpacks = 0,
				level = 8, spellname = "spell\000tail", listname = 17, listpname = "lists",
				isidle = true, n1 = 14, n2 = "15.9", n3 = 16,
				b1 = 0, b2 = false, b3 = 0, s1 = "one", s2 = "two", s3 = "three",
			}
			local priceRead = false
			if mode == "short" then values.ignore = 0 end
			_state = setmetatable({}, {
				__index = function(_, key)
					stateAccesses = stateAccesses .. key .. " "
					if key == "price" then priceRead = true end
					if key == "topic" then return priceRead and "12.9" or -1 end
					return values[key]
				end
			})
		end
	`)

	const suffix = " inbackpacks topic level spellname listname listpname isidle n1 n2 n3 b1 b2 b3 s1 s2 s3"
	for _, tc := range []struct {
		mode, ignoreKeys string
	}{
		{"full", "ignore ignorecapacity ignoreequipped"},
		{"short", "ignore"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			state, ok := w.hooks.RunNPCAction(npc, player, world.NPCActionContext{
				Code: "readStateOrder", Text: tc.mode, Params: []string{"|TEXT|"},
				State: world.NPCState{IsQueued: true, SellPrice: 31, BuyPrice: 32, N3: 90},
			})
			if !ok {
				t.Fatalf("_state read rejected: %s", w.log.String())
			}
			gotOrder := strings.TrimSpace(w.hooks.sharedNPCInterface().State().GetGlobal("stateAccesses").String())
			wantOrder := "price amount itemid subtype " + tc.ignoreKeys + suffix
			if gotOrder != wantOrder {
				t.Errorf("__index order = %q, want %q", gotOrder, wantOrder)
			}
			want := world.NPCState{
				IsQueued: true, SellPrice: 31, BuyPrice: 32,
				Price: 1, Amount: -2, ItemID: 2006, SubType: -1, Topic: 12, Level: 8,
				Ignore: true, InBackpacks: true, IsIdle: true,
				SpellName: "spell", ListName: "17", ListPluralName: "lists",
				N1: 14, N2: 15, N3: 1, B1: true, S1: "one", S2: "two", S3: "three",
			}
			if state != want {
				t.Errorf("state = %+v, want %+v", state, want)
			}
		})
	}
}

func TestNPCOriginalDatapack(t *testing.T) {
	w, host, a, _, p, _ := newNPCFixture(t)
	opts := datapack.NpcOptions{DataDir: w.d.DataDir, ModsDir: w.d.ModsDir}
	dir, err := os.ReadDir(filepath.Join(w.d.DataDir, "npc"))
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range dir {
		if key, ok := strings.CutSuffix(file.Name(), ".xml"); ok {
			def, _, err := datapack.LoadNpcByName(key, opts)
			if err != nil {
				t.Fatalf("%s: %v", key, err)
			}
			npc := new(world.NPC)
			if key == "Lua82Example" {
				npc = a
			}
			if !w.hooks.LoadNPC(npc, def) {
				t.Fatalf("%s: %s", key, w.log.String())
			}
		}
	}
	w.hooks.OnNPCSay(a, &p.Creature, enums.SPEAK_PRIVATE_PN, "hi")
	w.hooks.OnNPCSay(a, &p.Creature, enums.SPEAK_PRIVATE_PN, "wares")
	shop := host.shops[w.p.ID()]
	if len(shop.offers) != 4 || shop.buy.ID <= 0 || shop.sell.ID <= 0 {
		t.Fatalf("Lua82Example shop: %+v\n%s", shop, w.log.String())
	}
	w.hooks.OnNPCCloseChannel(a, p)
	if len(host.speech) == 0 {
		t.Fatal("channel close callback did not speak")
	}
	last := host.speech[len(host.speech)-1]
	if last != (npcTestSpeech{"Hmph!", enums.SPEAK_SAY, 0}) || len(w.m.npc.shop) != 0 {
		t.Fatalf("Lua82Example shop closed: speech = %+v, refs = %d", last, len(w.m.npc.shop))
	}
}
