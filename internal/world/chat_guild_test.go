// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"slices"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/enums"
)

func TestGuildTextAndInviteBoundaries(t *testing.T) {
	f := guildChatFixture(t)
	// Guild messages of the day must contain 3 to 224 bytes.
	motd := strings.Repeat("a", 222) + "é"
	f.say("Alice", "!setmotd "+motd)
	if got := f.gf.GetMotd(1); got != motd {
		t.Errorf("guild MOTD has %d bytes, want exact 224-byte text", len(got))
	}
	for _, invalid := range []string{"aa", motd + "a"} {
		f.say("Alice", "!setmotd "+invalid)
		if got := f.gf.GetMotd(1); got != motd {
			t.Errorf("MOTD changed after %d-byte update", len(invalid))
		}
	}
	f.say("Alice", "!invite Dan")
	f.say("Alice", "!invite Dan")
	f.s.must(func() {
		if got := f.s.pl("Dan").guild.invites; !slices.Equal(got, []uint32{1}) {
			t.Errorf("guild invitations = %v, want one", got)
		}
	})
}

func TestOfflineGuildWritesPropagatePersistenceFailures(t *testing.T) {
	f := guildChatFixture(t)
	gf := f.gf
	cancel, _ := CancelMessage(enums.RET_NOTPOSSIBLE)
	failed := only1("Alice", cancelText(cancel))

	f.s.must(func() { f.s.g.SetPersistence(rejectingGuildWriteStore{guildFake: gf, rejectWrite: true}) })
	f.check(t, "Alice", "!nick Gina, Tank", true, failed)
	f.check(t, "Alice", "!promote Gina", true, failed)
	f.check(t, "Alice", "!setmotd Hello guild", true, failed)
	f.check(t, "Alice", "!cleanmotd", true, failed)

	f.s.must(func() { f.s.g.SetPersistence(rejectingGuildWriteStore{guildFake: gf, rejectOwner: true}) })
	f.check(t, "Alice", "!nick Gina, Tank", true, all("Alice", `Alice has set the guildnick of Gina to "Tank".`, nil))
	f.check(t, "Alice", "!nick Hank, Tank", true, only1("Alice", cancelText("A player with that name is not in your guild.")))
	if gf.nicks[10] != "Tank" || gf.guilds[1].motd != "" {
		t.Fatalf("nickname=%q motd=%q", gf.nicks[10], gf.guilds[1].motd)
	}
	f.s.must(func() { gf.rankOf[10], gf.levels[10] = 12, 8 })
	f.check(t, "Alice", "!passleadership Gina", true, failed)
	f.check(t, "Alice", "!passleadership Bob", true, failed)
	f.s.must(func() {
		if gf.rankOf[10] != 12 || gf.guilds[1].owner != 1 ||
			f.s.pl("Alice").guildLevel != enums.GUILDLEVEL_LEADER || f.s.pl("Bob").guildLevel != enums.GUILDLEVEL_VICE {
			t.Fatal("failure to record owner changed leadership")
		}
		f.s.g.SetPersistence(gf)
	})
	f.check(t, "Alice", "!passleadership Gina", true, all("Alice", "Alice has passed the guild leadership to Gina.", nil))
	f.s.must(func() {
		if gf.rankOf[10] != 13 || gf.guilds[1].owner != 10 || f.s.pl("Alice").guildLevel != enums.GUILDLEVEL_VICE {
			t.Fatal("the new offline leader should also be the persisted owner of the guild")
		}
	})
}
