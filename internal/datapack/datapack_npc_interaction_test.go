// SPDX-License-Identifier: GPL-3.0-or-later

package datapack

import (
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/tools"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestNpcLoadNpcsDir(t *testing.T) {
	dir := t.TempDir()
	npcWrite(t, dir, "b.xml", `<npc name="B"/>`)
	npcWrite(t, dir, "a.xml", `<npc name="A" autowalk="1"/>`)
	bad := npcWrite(t, dir, "bad.xml", `<other/>`)
	broken := npcWrite(t, dir, "broken.xml", `<npc`)
	npcWrite(t, dir, "UPPER.XML", `<npc name="U"/>`)
	npcWrite(t, dir, "notes.txt", `<npc name="T"/>`)
	npcWrite(t, dir, "lib/inner.xml", `<npc name="I"/>`)
	npcWrite(t, dir, "scripts/inner2.xml", `<npc name="I2"/>`)
	if err := os.Mkdir(filepath.Join(dir, "dir.xml"), 0o755); err != nil {
		t.Fatal(err)
	}

	set, w, err := LoadNpcs(dir, NpcOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if set.Len() != 2 || set.Get("a") == nil || set.Get("b") == nil || set.Get("bad") != nil || set.Get("inner") != nil ||
		set.Get("UPPER") != nil || set.Get("A") != nil {
		t.Fatalf("catalog: len %d", set.Len())
	}
	if all := set.All(); all[0].Key() != "a" || all[1].Key() != "b" || all[0].Name() != "A" {
		t.Errorf("All: %q %q", all[0].Key(), all[1].Key())
	}
	f := set.Failed()
	if len(f) != 2 || f[0].Key != "bad" || f[0].File != bad || f[0].Err == nil || f[1].Key != "broken" || f[1].File != broken {
		t.Fatalf("Failed: %+v", f)
	}
	wantW := []string{
		"[Notice - Npc::Npc] NPC Name: A - autowalk has been deprecated, use walkinterval.",
		"[Error - Npc::loadFromXml] Malformed npc file (" + bad + ").",
		"[Warning - Npc::loadFromXml] Cannot load npc file (" + broken + ").",
		tools.LastXMLError(f[1].Err),
	}
	if got := npcMsgs(w); !reflect.DeepEqual(got, wantW) {
		t.Errorf("warnings:\n got %q\nwant %q", got, wantW)
	}

	if _, _, err := LoadNpcs(filepath.Join(dir, "nope"), NpcOptions{}); err == nil {
		t.Error("Missing directory did not return an error")
	}

	for _, suffix := range []string{"/", "/./"} {
		set, _, err := LoadNpcs(dir+suffix, NpcOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if npc := set.Get("a"); npc == nil || npc.File() != filepath.FromSlash(dir+suffix+"a.xml") {
			t.Errorf("directory with suffix %q: %+v", suffix, npc)
		}
	}
}

func TestNpcImmutable(t *testing.T) {
	nt, _ := npcLoadOne(t, `<npc><voices><voice text="v"/></voices><parameters><parameter key="k" value="v"/></parameters></npc>`)
	p := nt.Params()
	p[0].Value = "changed"
	m := nt.ParamMap()
	m["k"] = "changed"
	m["new"] = "x"
	v := nt.Voices()
	v[0].Text = "changed"
	if got, _ := nt.Param("k"); got != "v" || nt.Params()[0].Value != "v" || nt.Voices()[0].Text != "v" || len(nt.ParamMap()) != 1 {
		t.Errorf("internal value changed: %v %v %v", got, nt.Params(), nt.Voices())
	}

	dir := t.TempDir()
	npcWrite(t, dir, "a.xml", `<npc name="A"/>`)
	set, _, err := LoadNpcs(dir, NpcOptions{})
	if err != nil {
		t.Fatal(err)
	}
	all := set.All()
	all[0] = nil
	if set.All()[0] == nil || set.Get("a") == nil {
		t.Error("All returned its internal slice")
	}
}

func TestNpcInteractionIncludeOrder(t *testing.T) {
	dir := t.TempDir()
	write := func(file, xml string) { npcWrite(t, dir, file, xml) }
	write("npc/lib/shared.xml", `<interaction>
		<itemlist listid="s"><item id="65537" keywords="Case;Sensitive" name="singular" sellprice="-23" buyprice="120abc" subtype="-1"/>
			<item keywords="missing id"/><item id="88"/></itemlist>
		<interact event="OnBusy"><response text="waiting"/></interact>
		<include file="nested.xml"/>
	</interaction>`)
	write("npc/lib/nested.xml", `<interaction>
		<itemlist listid="s"><item id="10" keywords="ignored"/></itemlist>
		<include file="./shared.xml"/>
		<interact keywords="nested"><response text="included">
			<action name="script" value="return 1"/>
		</response></interact>
	</interaction>`)
	write("npc/lib/invalid.xml", `<npc/>`)
	write("npc/Ordered.xml", `<npc name="Order"><interaction defaultpublic="0">
		<interact keywords="before"><list>s</list><response text="before include"/></interact>
		<include file="shared.xml"/><include file="invalid.xml"/><include file="missing.xml"/>
		<interact keywords="Buy;|LIST|" event="ignored" topic="-8" focus="9" storageId="5500"
			storageValue="02" storageComp="GreaterOrEqual" param="Premium;Sorcerer">
			<keywords><text>Sell;|LIST|</text><text>MORE</text><![CDATA[not an alternative]]></keywords>
			<list>s</list>
			<response function="answer" knowspell="Light" param="Female;LowMoney" public="1" b1="1" b2="2" b3="1">
				<action name="level" value=" 42abc"/>
				<interact keywords="YES"><response text="first continuation"/></interact>
				<interact keywords="NO"><response text="second continuation"/></interact>
			</response>
			<response param="LowLevel"><action name="item" value="-9"/></response>
		</interact>
		<interact keywords="after"><response text="done"/></interact>
	</interaction></npc>`)
	npc, warnings, err := LoadNpcByName("Ordered", NpcOptions{DataDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	wantWarnings := []string{
		"Could not find a list id called: s",
		"Missing list item itemId", "Missing list item keywords", "Duplicate listId found: s",
		"Cyclic interaction include", "Malformed interaction file (invalid.xml)",
		"Cannot load interaction file (missing.xml)", "failed to load external entity",
	}
	if len(warnings) != len(wantWarnings) {
		t.Fatalf("warnings = %q", npcMsgs(warnings))
	}
	for i, want := range wantWarnings {
		if !strings.Contains(warnings[i].Msg, want) {
			t.Errorf("warning %d = %q, want %q", i, warnings[i].Msg, want)
		}
	}
	listItem := NpcListItem{ItemID: 65537, Keywords: "Case;Sensitive", Name: "singular", SellPrice: -23, BuyPrice: 120, Subtype: -1, HasSubtype: true}
	if got := npc.ItemLists(); !reflect.DeepEqual(got, []NpcItemList{{ID: "s", Items: []NpcListItem{listItem}}}) {
		t.Errorf("lists = %+v", got)
	}
	r := npc.Responses()
	if len(r) != 8 || !npc.HasBusyReply() || !r[1].Event || r[0].Output != "before include" ||
		r[1].Output != "waiting" || r[2].Output != "included" || r[7].Output != "done" {
		t.Fatalf("root order or onBusy = %+v", r)
	}
	for i, want := range []int{2, 4, 4, 8, 8, 13, 13, 15} {
		if r[i].Line != want {
			t.Errorf("response %d line = %d, want %d", i, r[i].Line, want)
		}
	}
	if r[0].XMLFile != npc.File() || filepath.Clean(r[1].XMLFile) != filepath.Join(dir, "npc", "lib", "shared.xml") ||
		filepath.Clean(r[2].XMLFile) != filepath.Join(dir, "npc", "lib", "nested.xml") {
		t.Errorf("response files = %q, %q, %q", r[0].XMLFile, r[1].XMLFile, r[2].XMLFile)
	}
	if got := r[2].Actions; len(got) != 1 || got[0].Kind != NpcActionScript || got[0].Line != 5 {
		t.Errorf("included script action = %+v", got)
	}
	first, second := r[3], r[4]
	if want := []string{"buy;Case;Sensitive", "sell;|list|", "more"}; !reflect.DeepEqual(first.Inputs, want) {
		t.Errorf("first expansion = %q, want %q", first.Inputs, want)
	}
	if want := []string{"buy;Case;Sensitive", "sell;Case;Sensitive", "more"}; !reflect.DeepEqual(second.Inputs, want) {
		t.Errorf("second expansion = %q, want %q", second.Inputs, want)
	}
	if first.Event || !first.Public || !first.Function || first.Output != "answer" ||
		first.Topic != -8 || first.Focus != 9 || first.StorageID != 5500 ||
		first.StorageValue != "02" || first.StorageComp != NpcStorageGreaterOrEqual ||
		first.KnowSpell != "Light" || !first.B1 || first.B2 || !first.B3 ||
		first.Params != NpcRespondPremium|NpcRespondSorcerer|NpcRespondFemale|NpcRespondLowMoney {
		t.Errorf("first response flags = %+v", first)
	}
	if got := first.SubResponses; len(got) != 2 || got[0].Output != "first continuation" || got[1].Output != "second continuation" ||
		got[0].XMLFile != npc.File() || got[1].XMLFile != npc.File() || got[0].Line != 10 || got[1].Line != 11 {
		t.Fatalf("continuations = %+v", got)
	}
	if len(first.Actions) != 8 || len(second.Actions) != 15 ||
		first.Actions[0].Kind != NpcActionSetListPluralName || first.Actions[1].Kind != NpcActionSetListName ||
		first.Actions[0].IntValue != -1 || first.Actions[1].IntValue != -1 ||
		first.Actions[2].Kind != NpcActionSetSubtype || first.Actions[3].Kind != NpcActionSetSubtype ||
		first.Actions[4].Kind != NpcActionSetBuyPrice || first.Actions[4].IntValue != 120 ||
		first.Actions[5].Kind != NpcActionSetSellPrice || first.Actions[5].IntValue != -23 ||
		first.Actions[6].Kind != NpcActionSetItem || first.Actions[6].IntValue != 65537 ||
		first.Actions[7].Kind != NpcActionSetLevel || first.Actions[7].IntValue != 42 {
		t.Fatalf("expanded action order = %+v", second.Actions)
	}
	later := r[5]
	if !later.Public || !later.Function || later.Output != "" || later.KnowSpell != "" || later.B1 || later.B2 || later.B3 ||
		later.Params != NpcRespondPremium|NpcRespondSorcerer|NpcRespondLowLevel || len(later.SubResponses) != 0 ||
		len(later.Actions) != 8 || later.Actions[7].Kind != NpcActionSetItem || later.Actions[7].IntValue != -9 {
		t.Errorf("sibling response properties = %+v", later)
	}
	r[3].Inputs[0], r[3].Actions[6].IntValue = "mutated", 0
	r[3].ListItems[0].ItemID, r[3].SubResponses[0].Output = 0, "mutated"
	lists := npc.ItemLists()
	lists[0].Items[0].ItemID = 0
	copied := npc.Responses()[3]
	if copied.Inputs[0] != "buy;Case;Sensitive" || copied.Actions[6].IntValue != 65537 ||
		copied.ListItems[0] != listItem || copied.SubResponses[0].Output != "first continuation" ||
		npc.ItemLists()[0].Items[0] != listItem {
		t.Fatal("readers mutated the definition")
	}
}

func TestNpcInteractionActionsAndZeroDivisors(t *testing.T) {
	dir := t.TempDir()
	path := npcWrite(t, dir, "actions.xml", `<npc name="Actions">
		<voices><voice text="skip this draw" interval2="0"/><voice text="keep" interval2="1" margin="-1"/></voices>
		<interaction idleinterval="0"><interact keywords="test" param="Bogus">
			<response text="literal" function="ignored" public="2">
				<action name="script">a<![CDATA[    return 1]]>b</action>
				<action name="script" value="attribute"><![CDATA[   longer than attribute]]></action>
				<action name="storage" key="5500" value="ignored" time="-5s"/>
				<action name="storage" key="-1" value="02"/>
				<action name="teleport" value="-1;65538;x;unused"/>
				<action name="teleport" value="|TEMPLE|"/>
				<action name="effect" value="teleport"/>
				<action name="TEACHSPELL" value="known"/>
				<action name="unteachspell" value="unknown"/>
				<action name="spell" value="|SPELL|"/>
				<action name="amount" value="|AMOUNT|"/>
				<action name="price" value="|BUYPRICE|"/>
				<action name="idle" value="-2"/>
				<action name="topic"/>
				<action name="invalid" value="ignored"/>
			</response>
		</interact></interaction>
	</npc>`)
	earliest := time.Now().Unix() - 5
	var checked []string
	npc, warnings, err := LoadNpc(path, NpcOptions{InstantSpellExists: func(name string) bool {
		checked = append(checked, name)
		return name == "known"
	}})
	latest := time.Now().Unix() - 5
	if err != nil {
		t.Fatal(err)
	}
	if got := npc.Voices(); npc.IdleInterval() != 0 || len(got) != 2 || got[0].Interval != 0 ||
		got[1].Interval != 1 || got[1].Margin != 0xffffffff {
		t.Errorf("voice/idle config = %+v, idle %d", got, npc.IdleInterval())
	}
	wantWarnings := []string{"interval2 is zero", "Unknown param Bogus", "instant spell called: unknown", "Unknown action invalid", "idleinterval is zero"}
	if len(warnings) != len(wantWarnings) {
		t.Fatalf("warnings = %q", npcMsgs(warnings))
	}
	for i, want := range wantWarnings {
		if !strings.Contains(warnings[i].Msg, want) {
			t.Errorf("warning %d = %q, want %q", i, warnings[i].Msg, want)
		}
	}
	if !reflect.DeepEqual(checked, []string{"known", "unknown"}) {
		t.Errorf("spell lookups = %v", checked)
	}
	got := npc.Responses()[0]
	if got.Function || got.Public || got.Output != "literal" || got.Topic != -1 || got.Focus != -1 ||
		got.StorageID != -1 || got.StorageComp != NpcStorageEqual {
		t.Errorf("defaults or literal precedence = %+v", got)
	}
	if len(got.Actions) != 13 {
		t.Fatalf("actions = %+v", got.Actions)
	}
	timestamp, err := strconv.ParseInt(got.Actions[2].StrValue, 10, 64)
	if err != nil || timestamp < earliest || timestamp > latest {
		t.Errorf("storage time = %q, want Unix seconds in [%d,%d]", got.Actions[2].StrValue, earliest, latest)
	}
	want := []NpcAction{
		{Kind: NpcActionScript, Line: 5, StrValue: "return 1"},
		{Kind: NpcActionScript, Line: 6, StrValue: "attribute"},
		{Kind: NpcActionSetStorage, Line: 7, Key: 5500, StrValue: got.Actions[2].StrValue},
		{Kind: NpcActionSetStorage, Line: 8, Key: -1, StrValue: "02"},
		{Kind: NpcActionTeleport, Line: 9, StrValue: "-1;65538;x;unused", Pos: position.New(65535, 2, 0)},
		{Kind: NpcActionTeleport, Line: 10, StrValue: "|TEMPLE|"},
		{Kind: NpcActionSetEffect, Line: 11, IntValue: int32(enums.MAGIC_EFFECT_TELEPORT)},
		{Kind: NpcActionTeachSpell, Line: 12, StrValue: "known"},
		{Kind: NpcActionUnteachSpell, Line: 13, StrValue: "unknown"},
		{Kind: NpcActionSetSpell, Line: 14, StrValue: "|SPELL|"},
		{Kind: NpcActionSetAmount, Line: 15, StrValue: "|AMOUNT|"},
		{Kind: NpcActionSetPrice, Line: 16, StrValue: "|BUYPRICE|"},
		{Kind: NpcActionSetIdle, Line: 17, IntValue: -2},
	}
	if !reflect.DeepEqual(got.Actions, want) {
		t.Errorf("actions\n got %+v\nwant %+v", got.Actions, want)
	}
}

func TestNpcInteractionMaterializeOriginalCatalog(t *testing.T) {
	opt := npcRealOpt(t)
	catalog, _, err := items.Load(filepath.Join(npcRefData, "items/items.otb"), filepath.Join(npcRefData, "items/items.xml"),
		items.Options{SkipItemsVersion: true})
	if err != nil {
		t.Fatal(err)
	}
	npc, warnings, err := LoadNpcByName("merchant glut", opt)
	if err != nil || len(warnings) != 0 {
		t.Fatalf("Merchant Glut: %v %q", err, npcMsgs(warnings))
	}
	responses := npc.MaterializeResponses(catalog)
	var wares, buy, sell *NpcResponse
	for i := range responses {
		r := &responses[i]
		switch r.Inputs[0] {
		case "wares":
			wares = r
		case "sell;|amount|;leather;armor":
			sell = r
		case "buy;|amount|;meat":
			buy = r
		}
	}
	if wares == nil || len(wares.ListItems) != 14 || len(wares.Actions) != 1 ||
		wares.Actions[0].Kind != NpcActionScript || !strings.Contains(wares.Actions[0].StrValue, "openShopWindow(cid, itemlist, -1, -1)") {
		t.Fatalf("wares = %+v", wares)
	}
	list := wares.ListItems
	if list[2].ItemID != 2467 || list[2].BuyPrice != 100 || list[2].SellPrice != 10 || list[2].Name != "" || list[2].Subtype != -1 ||
		list[4].ItemID != 2006 || list[4].Subtype != 1 || !list[4].HasSubtype || list[9].ItemID != 2128 {
		t.Errorf("wares order and prices = %+v", list)
	}
	if sell == nil || sell.Actions[1].StrValue != "a leather armor" || sell.Actions[2].IntValue != -1 ||
		len(sell.SubResponses) != 3 || sell.SubResponses[0].Params != NpcRespondNoAmount ||
		sell.SubResponses[1].Params != NpcRespondLowAmount || sell.SubResponses[2].Actions[0].Kind != NpcActionSellItem {
		t.Errorf("sell = %+v", sell)
	}
	if buy == nil || buy.Actions[2].IntValue != 1 || buy.Actions[3].IntValue != 1 {
		t.Errorf("buy stackable = %+v", buy)
	}

	defaults, warnings := npcLoadOne(t, `<npc><interaction>
		<itemlist listid="s"><item id="2005" keywords="bucket"/><item id="2016" keywords="splash"/>
			<item id="2674" subtype="-1" keywords="explicit"/><item id="-1" name="unknown" keywords="unknown"/></itemlist>
		<interact keywords="|LIST|"><list>s</list><response/></interact>
	</interaction></npc>`)
	if len(warnings) != 0 {
		t.Fatalf("defaults warnings = %q", npcMsgs(warnings))
	}
	materialized := defaults.MaterializeResponses(catalog)
	if len(materialized) != 4 || materialized[0].Actions[2].IntValue != 0 || materialized[1].Actions[2].IntValue != 0 ||
		materialized[2].Actions[2].IntValue != -1 || materialized[3].Actions[2].IntValue != -1 ||
		materialized[3].Actions[0].StrValue != "unknown" || defaults.Responses()[0].Actions[2].IntValue != -1 {
		t.Errorf("catalog defaults = %+v", materialized)
	}
}
