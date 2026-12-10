// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
	lua "github.com/yuin/gopher-lua"
)

func TestPlayerItemMoneySexAndDialog(t *testing.T) {
	w := newTestWorld(t)
	w.host.removeMoneyOK = true
	w.p.saveResult = true
	w.mustCast(t, `
		assert(doPlayerPopupFYI(cid, "hi") and doShowTextDialog(cid, 65536 + 2597, "text"))
		assert(doPlayerAddMoney(cid, -3) and doPlayerRemoveMoney(cid, 5000))
		assert(doPlayerSetSex(cid, 4294967296 + 1) and doPlayerAddPremiumDays(cid, -2147483649))
		assert(doPlayerSave(cid) and doPlayerSave(cid, true) and doPlayerSetGroupId(cid, 99))
	`)
	wantP := []string{`SendFYIBox("hi")`, `ShowTextDialog(2597,"text")`, "SetSex(1)", "Save(false)", "Save(true)", "SetGroup(99)"}
	if !slices.Equal(w.p.calls, wantP) {
		t.Errorf("Player = %q, want %q", w.p.calls, wantP)
	}
	wantH := []string{"AddMoney(268435457,-3)", "RemoveMoney(268435457,5000)", "AddPremiumDays(268435457,2147483647)"}
	if !slices.Equal(w.host.calls, wantH) {
		t.Errorf("Host = %q, want %q", w.host.calls, wantH)
	}

	w.p.calls, w.host.calls = nil, nil
	w.castBody(t, `assert(doPlayerAddItemEx(`+ghostCID+`, 1, false, 11) == false)`)
	w.wantLog(t, "(luaDoPlayerAddItemEx) Invalid slot.\n")
	if strings.Contains(w.log.String(), "Player not found") {
		t.Errorf("the slot should be checked before the player:\n%s", w.log.String())
	}
	w.castBody(t, `assert(doPlayerAddItemEx(`+ghostCID+`, 1) == false)`)
	w.wantLog(t, "(luaDoPlayerAddItemEx) Player not found\n")
	w.castBody(t, `assert(doPlayerAddItemEx(cid, 123456) == false)`)
	w.wantLog(t, "(luaDoPlayerAddItemEx) Item not found\n")
	w.castBody(t, `assert(doPlayerAddItemEx(cid, doCreateItemEx(2160, 1), true, 3) == 1)`)
	if len(w.host.added) != 1 {
		t.Errorf("AddPlayerItem called %d times", len(w.host.added))
	}
	w.castBody(t, `assert(doPlayerAddMoney(`+ghostCID+`, 1) == false and doPlayerSave(`+ghostCID+`) == false)`)
	w.wantLog(t, "(luaDoPlayerAddMoney) Player not found\n", "(luaDoPlayerSave) Player not found\n")
}

type bankPlayer struct {
	*fakeUnit
	money    int64
	transfer func(string, uint64) bool
}

type bankHost struct {
	*fakeHost
	player *bankPlayer
}

func TestBankDepositWithdrawAndTransfer(t *testing.T) {
	d, log := realDeps(t)
	configPath := filepath.Join(t.TempDir(), "config.lua")
	setBank := func(enabled bool) {
		t.Helper()
		if err := os.WriteFile(configPath, []byte("bankSystem = "+strconv.FormatBool(enabled)), 0o600); err != nil {
			t.Fatal(err)
		}
		cfg, err := config.Load(configPath)
		if err != nil {
			t.Fatal(err)
		}
		d.Config = cfg
	}
	setBank(true)

	source := &bankPlayer{fakeUnit: &fakeUnit{id: 0x10000001}, money: 150}
	source.SetBalance(1000)
	setTestPorts(d, &bankHost{fakeHost: &fakeHost{}, player: source})
	NewScriptRuntime(d)
	in := d.newInterface("Player account API")
	in.InitState()
	defer in.CloseState()

	run := func(code string) {
		t.Helper()
		if !in.LoadBuffer("local cid = 0x10000001\n" + code) {
			t.Fatalf("Lua: %s\n%s", code, log)
		}
	}
	check := func(balance uint64, money int64) {
		t.Helper()
		if source.Balance() != balance || source.money != money {
			t.Fatalf("bank balance and cash = %d/%d, want %d/%d", source.Balance(), source.money, balance, money)
		}
	}

	run("assert(doPlayerDepositMoney(cid, 120) == true)")
	check(1120, 30)
	run("assert(doPlayerWithdrawMoney(cid, 70) == true)")
	check(1050, 100)
	run("assert(doPlayerDepositMoney(cid, 101) == false); assert(doPlayerWithdrawMoney(cid, 1051) == false)")
	check(1050, 100)

	type transferCall struct {
		name   string
		amount uint64
	}
	var calls []transferCall
	var recipientBalance uint64
	source.transfer = func(name string, amount uint64) bool {
		calls = append(calls, transferCall{name, amount})
		if !d.Config.Bool(config.BankSystem) || amount > source.Balance() || name != "Bob" {
			return false
		}
		source.SetBalance(source.Balance() - amount)
		recipientBalance += amount
		return true
	}

	run("assert(doPlayerTransferMoneyTo(cid, 'Bob', 1051) == false)")
	run("assert(doPlayerTransferMoneyTo(cid, 'Missing', 10) == false)")
	check(1050, 100)
	if recipientBalance != 0 {
		t.Fatalf("recipient was credited after rejected transfers: %d", recipientBalance)
	}
	run("assert(doPlayerTransferMoneyTo(cid, 'Bob', 50) == true)")
	check(1000, 100)
	if recipientBalance != 50 {
		t.Fatalf("Bob's balance = %d, want 50", recipientBalance)
	}
	run("assert(doPlayerSetBalance(cid, 1099511627776) == true)")
	run("assert(getPlayerBalance(cid) == 1099511627776)")
	run("assert(doPlayerTransferAllMoneyTo(cid, 'Bob') == true)")
	check(0, 100)
	if recipientBalance != 1<<40+50 {
		t.Fatalf("Bob's balance after transferring all funds = %d", recipientBalance)
	}

	run("assert(doPlayerSetBalance(cid, 1000) == true)")
	setBank(false)
	run("assert(doPlayerDepositMoney(cid, 10) == false); assert(doPlayerWithdrawMoney(cid, 10) == false)")
	run("assert(doPlayerTransferMoneyTo(cid, 'Bob', 10) == false)")
	check(1000, 100)
	if recipientBalance != 1<<40+50 {
		t.Fatalf("disabled bank changed Bob's balance: %d", recipientBalance)
	}
	run("assert(doPlayerSetBalance(cid, -1) == true); assert(getPlayerBalance(cid) == 0)")
	check(^uint64(0), 100)
	run("assert(doPlayerSetBalance(cid + 1, 1) == false); assert(doPlayerTransferMoneyTo(cid + 1, 'Bob', 1) == false)")
	check(^uint64(0), 100)
	if strings.Count(log.String(), "Player not found") != 2 {
		t.Fatalf("want two errors for the missing player: %s", log)
	}

	want := []transferCall{{"Bob", 1051}, {"Missing", 10}, {"Bob", 50}, {"Bob", 1 << 40}, {"Bob", 10}}
	if !slices.Equal(calls, want) {
		t.Errorf("transfer calls = %v, want %v", calls, want)
	}
}

func TestPlayerInfo(t *testing.T) {
	w := newTestWorld(t)
	w.p.access, w.p.ghost = 5, 3
	w.p.accountID, w.p.accountName, w.p.premiumDays = 0xFFFFFFF0, "acc", 65535
	w.p.balance, w.p.ip = 1<<40, 0xC0A80164
	w.p.guildID, w.p.guildName, w.p.rankID, w.p.rankName, w.p.guildNick, w.p.guildLevel = 7, "Clan", 9, "Leader", "nick", 3
	w.mustCast(t, `
		assert(getPlayerAccess(cid) == 5 and getPlayerGhostAccess(cid) == 3)
		assert(getPlayerAccountId(cid) == 4294967280 and getPlayerAccount(cid) == "acc")
		assert(getPlayerPremiumDays(cid) == 65535)
		assert(getPlayerBalance(cid) == 1099511627776 and getPlayerIp(cid) == 3232235876)
		assert(getPlayerGuildId(cid) == 7 and getPlayerGuildName(cid) == "Clan" and getPlayerGuildRankId(cid) == 9)
		assert(getPlayerGuildRank(cid) == "Leader" and getPlayerGuildNick(cid) == "nick" and getPlayerGuildLevel(cid) == 3)
	`)
	cfg, err := w.d.Config.(*config.Config).WithBool(config.BankSystem, false)
	if err != nil {
		t.Fatal(err)
	}
	w.d.Config = cfg
	w.mustCast(t, `assert(getPlayerBalance(cid) == 0)`)
	w.d.Config = w.d.Config.(*config.Config)

	w.castBody(t, `
		assert(getPlayerAccess(`+ghostCID+`) == false) assert(getPlayerGhostAccess(`+ghostCID+`) == false)
		assert(getPlayerAccountId(`+ghostCID+`) == false) assert(getPlayerAccount(`+ghostCID+`) == false)
		assert(getPlayerPremiumDays(`+ghostCID+`) == false) assert(getPlayerBalance(`+ghostCID+`) == false)
		assert(getPlayerIp(`+ghostCID+`) == false)
	`)
	for _, n := range []string{"1", "2", "19", "20", "21", "22", "28"} {
		w.wantLog(t, "(internalGetPlayerInfo) Player not found when requesting player info #"+n+"\n")
	}
}

func TestPlayerItemMoneyAndSkillCounts(t *testing.T) {
	w := newTestWorld(t)
	w.p.money, w.p.magLevel, w.p.rawMag = 1<<33, 60, 55
	w.p.itemCount = map[uint16]uint32{2160: 12, 2148: 3}
	w.p.skills = map[uint32]uint32{0: 10, 6: 77}
	w.mustCast(t, `
		assert(getPlayerMoney(cid) == 8589934592)
		assert(getPlayerItemCount(cid, 2160) == 12 and getPlayerItemCount(cid, 65536 + 2148, 4294967296 + 5) == 3)
		assert(getPlayerMagLevel(cid) == 60 and getPlayerMagLevel(cid, true) == 55 and getPlayerMagLevel(cid, 0) == 60)
		assert(getPlayerSkillLevel(cid, 0) == 10 and getPlayerSkillLevel(cid, 6) == 77 and getPlayerSkillLevel(cid, 7) == false)
	`)
	if want := []string{"ItemCount(2160,-1)", "ItemCount(2148,5)"}; !slices.Equal(w.p.calls, want) {
		t.Errorf("ItemCount = %q, want %q", w.p.calls, want)
	}
	w.castBody(t, `assert(getPlayerMoney(`+ghostCID+`) == false and getPlayerItemCount(`+ghostCID+`, 1) == false)
		assert(getPlayerMagLevel(`+ghostCID+`) == false and getPlayerSkillLevel(`+ghostCID+`, 0) == false)`)
	if n := strings.Count(w.log.String(), "Player not found\n"); n != 4 {
		t.Errorf("'Player not found' errors = %d, want 4:\n%s", n, w.log.String())
	}
}

func TestCreature(t *testing.T) {
	w := newTestWorld(t)
	other := w.host.add(&fakeUnit{id: 0x10000002, name: "Other", pos: testPos, monster: true})
	w.p.health, w.p.maxHealth, w.p.mana, w.p.maxMana, w.p.speed = 150, 200, 50, 60, 220
	w.p.target, w.p.dir = other, position.Direction(2)
	w.p.lastPos = position.Position{X: 99, Y: 98, Z: 7}
	w.p.outfit = enums.Outfit{LookType: 128, LookHead: 78, LookAddons: 3}
	w.host.closestFree, w.host.closestOK = position.Position{X: 101, Y: 100, Z: 7}, true
	w.host.illusion, w.host.summon = enums.RET_NOERROR, enums.RET_NOERROR
	w.mustCast(t, `
		assert(getCreatureHealth(cid) == 150 and getCreatureMaxHealth(cid) == 200 and getCreatureMana(cid) == 50)
		assert(getCreatureMaxMana(cid) == 60 and getCreatureSpeed(cid) == 220 and getCreatureLookDirection(cid) == 2)
		assert(getCreatureTarget(cid) == 0x10000002 and getCreatureTarget(0x10000002) == 0)
		local lp = getCreatureLastPosition(cid)
		assert(lp.x == 99 and lp.y == 98 and lp.z == 7 and lp.stackpos == 0)
		local o = getCreatureOutfit(cid)
		assert(o.lookType == 128 and o.lookHead == 78 and o.lookAddons == 3 and o.lookTypeEx == 0)
		local f = getClosestFreeTile(cid, {x = 100, y = 100, z = 7}, 1, 0)
		assert(f.x == 101 and f.stackpos == 0)
		assert(doCreatureChangeOutfit(cid, {lookType = 65536 + 130, lookHead = 256 + 4}))
		assert(doSetItemOutfit(cid, 2160) and doSetItemOutfit(cid, 65536 + 2160, 5) == false)
		assert(doSetMonsterOutfit(cid, "rat", 9000))
		assert(doSummonMonster(cid, "rat") == 1)
	`)
	want := []string{
		"ClosestFreeTile(268435457," + testPos.String() + ",true,false)",
		"ChangeOutfit(268435457,{LookType:130 LookTypeEx:0 LookHead:4 LookBody:0 LookLegs:0 LookFeet:0 LookAddons:0})",
		"IllusionItem(268435457,2160,-1)",
		`IllusionMonster(268435457,"rat",9000)`,
		`PlaceSummon(268435457,"rat")`,
	}
	if !slices.Equal(w.host.calls, want) {
		t.Errorf("Host = %q\nwant %q", w.host.calls, want)
	}
	w.host.closestOK = false
	w.mustCast(t, `assert(getClosestFreeTile(cid, {x = 1, y = 1, z = 7}) == false)`)
	if code := w.castBody(t, strings.Repeat(`assert(getCreatureHealth(`+ghostCID+`) == false)`+"\n", 1)+`
		assert(getCreatureMaxHealth(`+ghostCID+`) == false and getCreatureTarget(`+ghostCID+`) == false)
		assert(doSummonMonster(`+ghostCID+`, "x") == false and doSetItemOutfit(`+ghostCID+`, 1) == false)
		assert(getCreatureOutfit(`+ghostCID+`) == false)`); code != enums.RET_NOERROR {
		t.Fatalf("invalid creature calls returned %v: %s", code, w.log.String())
	}
	w.wantLog(t, "(luaGetCreatureHealth) Creature not found\n", "(luaDoSummonMonster) Creature not found\n",
		"(luaSetItemOutfit) Creature not found\n", "(luaGetCreatureOutfit) Creature not found\n")
}

func TestSpellbookSortMatchesLua51(t *testing.T) {
	w := newTestWorld(t)
	vm := w.m.Actions.Interface()
	stubs, err := os.ReadFile("testdata/spellbook_stubs.lua")
	if err != nil {
		t.Fatal(err)
	}
	code := string(stubs) + `
OUT = nil
doShowTextDialog = function(cid, id, str) OUT = str end
dofile("` + referenceRoot + `data/actions/scripts/other/spellbook.lua")
onUse(1, {itemid = 2175}, {x = 1, y = 1, z = 7}, nil, {x = 1, y = 1, z = 7})
`
	if !vm.LoadBuffer(code) {
		t.Fatal(w.log.String())
	}
	want, err := os.ReadFile("testdata/spellbook_golden.txt")
	if err != nil {
		t.Fatal(err)
	}
	if got := lua.LVAsString(vm.State().GetGlobal("OUT")); got != string(want) {
		t.Errorf("spellbook.lua\n--- port ---\n%s\n--- Lua 5.1 ---\n%s", got, want)
	}
}
