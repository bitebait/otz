// SPDX-License-Identifier: GPL-3.0-or-later

package datapack_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/luavm"
	"github.com/bitebait/otz/internal/script"
	"github.com/bitebait/otz/internal/tools"
)

func TestModDatapackHandlers(t *testing.T) {
	root := t.TempDir()
	mods := filepath.Join(root, "mods")
	if err := os.Mkdir(mods, 0o700); err != nil {
		t.Fatal(err)
	}
	write := func(path, xml string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(xml), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	modPath := filepath.Join(mods, "content.xml")
	write(modPath, `<mod name="content" enabled="yes">
		<quest name="Mod" id="42"/>
		<quest name="Mod"><mission><missionstate description="missing ID"/></mission></quest>
		<outfit id="10" name="Mod outfit"><list looktype="300" gender="0;1"/></outfit>
		<outfit id="11"><list gender="0"/></outfit>
		<vocation id="8" name="Mod vocation"/>
		<vocation name="missing ID"/>
		<group id="7" name="Mod group"/>
		<group name="missing ID"/>
		<channel id="15"/>
		<channel id="18" name="Mod channel"><vocation name="Mod vocation"/></channel>
		<channel id="16" name="Unchanged"/>
	</mod>`)
	write(filepath.Join(mods, "disabled.xml"), `<mod name="disabled" enabled="no"><group id="99"/></mod>`)
	write(filepath.Join(mods, "malformed.xml"), `<mod name="malformed" enabled="yes"><group id="98"></mod>`)

	var quests *datapack.Quests
	var outfits *datapack.Outfits
	var vocations *datapack.Vocations
	var groups *datapack.Groups
	var channels *datapack.Channels
	var chatUpdates []*datapack.Channels
	var chatCatalogs []*datapack.Channels
	var warnings []datapack.Warning
	appendWarnings := func(ws []datapack.Warning) { warnings = append(warnings, ws...) }
	manager := script.NewScriptManager(&script.Deps{
		DataDir: root + "/", ModsDir: mods + "/", Stack: &luavm.EnvStack{},
	})
	t.Cleanup(manager.CloseCreatureAndGlobalEvents)
	t.Cleanup(manager.Weapons.Interface().Close)
	t.Cleanup(manager.Spells.Close)
	t.Cleanup(manager.Actions.Interface().Close)
	t.Cleanup(manager.TalkActions.Interface().Close)
	t.Cleanup(manager.MoveEvents.Interface().Close)
	manager.Handlers = script.ModHandlers{
		Quest: func(p *tools.XMLNode, loaded bool) {
			next, ws := quests.WithModQuest(p, loaded)
			quests = next
			appendWarnings(ws)
		},
		Outfit: func(p *tools.XMLNode) {
			next, ws := outfits.WithModOutfit(p)
			outfits = next
			appendWarnings(ws)
		},
		Vocation: func(p *tools.XMLNode) {
			next, ws := vocations.WithModVocation(p)
			vocations = next
			appendWarnings(ws)
		},
		Group: func(p *tools.XMLNode) {
			next, ws := groups.WithModGroup(p)
			groups = next
			appendWarnings(ws)
		},
		Channel: func(p *tools.XMLNode) {
			next, update, ws := channels.WithModChannel(p, vocations)
			channels = next
			if update != nil {
				chatUpdates = append(chatUpdates, update)
				chatCatalogs = append(chatCatalogs, next)
			}
			appendWarnings(ws)
		},
	}
	if !manager.LoadMods() {
		t.Fatal("LoadMods failed")
	}
	stats := manager.ModStats()
	if stats.Loaded != 2 || stats.Disabled != 1 || stats.Failed != 1 || len(stats.Unhandled) != 0 ||
		stats.Handled["quest"] != 2 || stats.Handled["outfit"] != 2 || stats.Handled["vocation"] != 2 ||
		stats.Handled["group"] != 2 || stats.Handled["channel"] != 3 {
		t.Fatalf("mod statistics: %+v", stats)
	}
	if quests.Len() != 2 || quests.All()[0].ID != 42 || quests.All()[1].ID != 43 || quests.LastID() != 44 {
		t.Fatalf("initial quests: %v, next ID %d", quests.All(), quests.LastID())
	}
	if outfits.Len() != 1 || !slices.Equal(vocations.IDs(), []uint32{8}) || !slices.Equal(groups.IDs(), []uint32{7}) {
		t.Fatalf("outfits=%d, vocations=%v, groups=%v", outfits.Len(), vocations.IDs(), groups.IDs())
	}
	for _, sex := range []uint16{0, 1} {
		if outfit, ok := outfits.ByIDAndSex(10, sex); !ok || outfit.LookType != 300 {
			t.Fatalf("outfit for sex %d: %+v", sex, outfit)
		}
	}
	channel, ok := channels.Get(18)
	if !ok || channels.Len() != 2 || len(chatUpdates) != 2 || !channel.CheckVocation(8) || channel.CheckVocation(7) {
		t.Fatalf("channels=%d, vocation filter: %+v", channels.Len(), channel)
	}
	if channels.PartyNameDefined || chatUpdates[0].PartyNameDefined || chatUpdates[1].PartyNameDefined {
		t.Fatal("Mod without a party node published a party name")
	}
	wantWarnings := []string{"Missing missionId", "Missing looktype", "Missing vocation id", "Missing group id", "Missing name for channel"}
	if len(warnings) != len(wantWarnings) {
		t.Fatalf("warnings: %v", warnings)
	}
	for i, want := range wantWarnings {
		if !strings.Contains(warnings[i].Msg, want) {
			t.Errorf("warning %d = %q, want %q", i, warnings[i].Msg, want)
		}
	}

	basePath := filepath.Join(root, "quests.xml")
	if got, _, err := datapack.LoadQuestsWithMods(basePath, quests); err == nil || got != quests {
		t.Fatalf("missing file: quests=%p, error=%v", got, err)
	}
	write(basePath, `<quests><quest name="mod"/></quests>`)
	var err error
	quests, warnings, err = datapack.LoadQuestsWithMods(basePath, quests)
	if err != nil || len(warnings) != 0 || quests.Len() != 3 || quests.All()[2].ID != 44 || quests.LastID() != 45 {
		t.Fatalf("quests at INIT: catalog=%+v, warnings=%v, error=%v", quests, warnings, err)
	}

	oldQuests, oldOutfits, oldVocations, oldGroups, oldChannels := quests, outfits, vocations, groups, channels
	chatUpdates = nil
	chatCatalogs = nil
	write(modPath, `<mod name="content" enabled="yes">
		<quest name="Mod"/>
		<outfit id="10" override="yes"><list looktype="301" gender="0"/></outfit>
		<vocation id="8" name="Updated"/>
		<group id="7" name="Updated"/>
		<channel id="18" name="Duplicate"/>
		<channel id="18" name="Updated" override="yes"><vocation name="Updated"/></channel>
		<channel id="1" name="Party"/>
		<channel id="65535" name="Private"/>
		<channel id="1" name=""/>
	</mod>`)
	if !manager.ReloadMods() {
		t.Fatal("ReloadMods failed")
	}
	if got := quests.All(); len(got) != 2 || got[0].Name != "mod" || got[0].ID != 44 ||
		got[1].Name != "Mod" || got[1].ID != 45 || quests.LastID() != 46 || oldQuests.Len() != 3 {
		t.Fatalf("quests after reload: %v, next ID %d", got, quests.LastID())
	}
	before, _ := oldOutfits.ByIDAndSex(10, 0)
	after, _ := outfits.ByIDAndSex(10, 0)
	otherSex, _ := outfits.ByIDAndSex(10, 1)
	if before.LookType != 300 || after.LookType != 301 || otherSex.LookType != 300 || outfits.Len() != 2 {
		t.Fatalf("outfit override: previous=%+v, current=%+v, other sex=%+v", before, after, otherSex)
	}
	if oldVocations.Get(8).Name != "Mod vocation" || vocations.Get(8).Name != "Updated" ||
		oldGroups.Get(7).FullName != "Mod group" || groups.Get(7).FullName != "Updated" {
		t.Fatal("Failed to replace or preserve the vocation and group catalogs")
	}
	oldUnchanged, _ := oldChannels.Get(16)
	unchanged, _ := channels.Get(16)
	updated, _ := channels.Get(18)
	if unchanged != oldUnchanged || channel.Name != "Mod channel" || updated.Name != "Updated" ||
		!updated.CheckVocation(8) || updated.CheckVocation(7) || !channels.PartyNameDefined || channels.PartyName != "" ||
		channels.Private.Name != "Private" {
		t.Fatalf("channels after reload: normal=%+v, party=%q, private=%+v", updated, channels.PartyName, channels.Private)
	}
	if len(chatUpdates) != 4 || !slices.Equal(chatUpdates[0].All(), []*datapack.Channel{updated}) || chatUpdates[0].PartyNameDefined ||
		chatUpdates[1].Len() != 0 || !chatUpdates[1].PartyNameDefined || chatUpdates[1].PartyName != "Party" || chatUpdates[1].Private != nil ||
		chatUpdates[2].Len() != 0 || chatUpdates[2].PartyNameDefined || chatUpdates[2].PartyName != "" || chatUpdates[2].Private != channels.Private ||
		chatUpdates[3].Len() != 0 || !chatUpdates[3].PartyNameDefined || chatUpdates[3].PartyName != "" || chatUpdates[3].Private != nil {
		t.Fatalf("chat updates during reload: %+v", chatUpdates)
	}
	if afterPrivate := chatCatalogs[2]; !afterPrivate.PartyNameDefined || afterPrivate.PartyName != "Party" {
		t.Fatalf("private channel changed the party name: %+v", afterPrivate)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0].Msg, "Duplicated channel with id: 18") {
		t.Fatalf("reload warnings: %v", warnings)
	}
}

func TestChannelsPartyNamePresence(t *testing.T) {
	for _, test := range []struct {
		name    string
		xml     string
		value   string
		defined bool
	}{
		{name: "omitted", xml: `<channel id="2" name="Public"/>`},
		{name: "missing attribute", xml: `<channel id="1"/>`},
		{name: "named", xml: `<channel id="1" name="Party"/>`, value: "Party", defined: true},
		{name: "empty replaces name", xml: `<channel id="1" name="Party"/><channel id="1" name=""/>`, defined: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "channels.xml")
			if err := os.WriteFile(path, []byte("<channels>"+test.xml+"</channels>"), 0o600); err != nil {
				t.Fatal(err)
			}
			channels, _, err := datapack.LoadChannels(path, nil)
			if err != nil {
				t.Fatal(err)
			}
			if channels.PartyNameDefined != test.defined || channels.PartyName != test.value {
				t.Fatalf("party name = %q, set = %t, want %q, set = %t",
					channels.PartyName, channels.PartyNameDefined, test.value, test.defined)
			}
		})
	}
}
