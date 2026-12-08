// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/enums"
)

func TestBanKickAndInFight(t *testing.T) {
	for _, tc := range []struct {
		name         string
		refuse, veto bool
	}{
		{name: "ban accepted"},
		{name: "ban refused by store", refuse: true},
		{name: "kick vetoed by logout", veto: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s, cl := combatScenario(t, "useFragHandler = true\nuseBlackSkull = false\n", cfx{"Alice", pos(110, 105, 7), 4}, cfx{"Bob", pos(111, 105, 7), 4})
				var start, kickAt time.Time
				var kicks int
				s.must(func() {
					g, k, v := s.g, s.pl("Alice"), s.pl("Bob")
					clockAt(g, 1_000_000_000)
					k.skull = enums.SKULL_RED
					k.addInFightTicksFor(false, 60000)
					prepareVictim(v)
					v.addDamagePoints(&k.Creature, 10)
					s.store.banRefuse = tc.refuse
					s.store.unjustified = map[uint32][]int64{k.guid: {999900, 999800, 999700, 999600, 999500}}
					cl["Alice"].verbose = true
					mark := len(cl["Alice"].events())
					start = time.Now()
					if !g.creatureOnDeath(&v.Creature) {
						t.Fatal("frag death")
					}
					want := []string{"text:0x15:Warning! The murder of Bob was not justified."}
					got := only(since(cl["Alice"], mark), "text:0x15", "text:0x19")
					if !tc.refuse {
						want = append(want, "text:0x19:You have been banished.")
					}
					wantEvents(t, "frag and Ban warning", got, want)
					a := k.getCondition(conditionInFight, enums.CONDITIONID_DEFAULT, 0)
					if a == nil || a.Ticks != g.cfgNum(config.WhiteSkullTime) || !k.pzLocked || k.IsRemoved() {
						t.Fatal("credit renews INFIGHT and still leaves the attacker connected")
					}
					s.scripts.logoutOK = func(force bool) bool {
						if !force {
							t.Error("kick must force logout")
						}
						kickAt = time.Now()
						kicks++
						return !tc.veto
					}
				})
				<-time.After(time.Second)
				synctest.Wait()
				if tc.refuse {
					if kicks != 0 {
						t.Errorf("database refusal scheduled %d kicks", kicks)
					}
				} else if kicks != 1 || kickAt.Sub(start) != time.Second {
					t.Errorf("kick count = %d, delay = %v, want one kick after one second", kicks, kickAt.Sub(start))
				}
				wantOnline := tc.refuse || tc.veto
				if on, client := s.presence("Alice"); on != wantOnline || client != wantOnline {
					t.Errorf("player online = %t, has client = %t, want both %t", on, client, wantOnline)
				}
			})
		})
	}
}
