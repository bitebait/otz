// SPDX-License-Identifier: GPL-3.0-or-later

package protologin

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/world"
)

func (s distributedLoginStore) LoadAccount(id uint32, preLoad bool) persist.Account {
	if !preLoad {
		panic("distributed login queried characters of the local world")
	}
	a := s.fakeStore.LoadAccount(id, false)
	a.Characters = nil
	return a
}

type distributedLoginStore struct{ *fakeStore }

func loadWorldServerFixture(t *testing.T) *datapack.GameServers {
	t.Helper()
	path := filepath.Join(t.TempDir(), "servers.xml")
	xml := `<servers>
		<server id="0" name="Sul" address="127.0.0.17" port="7173" versionMin="860" versionMax="900"/>
		<server id="-1" name="Norte" ip="0177.0x2" port="70000" versionMin="800" versionMax="860"/>
		<server id="3" name="Futuro" address="127.0.0.3" port="7174" versionMin="861" versionMax="900"/>
		<server id="4" name="uint32 Version" address="127.0.0.4" port="7175" versionMin="66396" versionMax="66396"/>
	</servers>`
	if err := os.WriteFile(path, []byte(xml), 0600); err != nil {
		t.Fatal(err)
	}
	servers, warnings, err := datapack.LoadGameServers(path)
	if err != nil || len(warnings) != 0 {
		t.Fatalf("servers.xml: warnings=%v, err=%v", warnings, err)
	}
	return servers
}

func TestWorldCatalog_LastWorldIDWins(t *testing.T) {
	servers := loadWorldServerFixture(t)
	store := newStore(sha1Acc(2, "acc", "secret", "LocalOnly"))
	e := newEnvWithDeps(t, store, []IPMask{{IP: loopbackIP}}, func(d *Deps) {
		d.Store = distributedLoginStore{store}
		d.WorldCatalog = &WorldCatalog{
			Servers: servers,
			LoadCharacters: func(id uint32) []WorldCharacter {
				if id != 2 {
					t.Errorf("query of the catalog for account %d, expected 2", id)
					return nil
				}
				return []WorldCharacter{
					{Name: "Zoe", WorldID: 0},
					{Name: "Future", WorldID: 3},
					{Name: "Alice", WorldID: 0},
					{Name: "Zoe", WorldID: ^uint32(0)}, // The last known world wins.
					{Name: "Zoe", WorldID: 99},         // An unknown world does not overwrite the prior entry.
					{Name: "TooHigh", WorldID: 4},
					{Name: "Unknown", WorldID: 99},
				}
			},
		}
	}, flag(config.AccountManager, true), flag(config.OnOrOffCharlist, true))
	e.board.SetPlayers([]world.PlayerInfo{{Name: "Alice"}})

	got := decodeLogin(t, dialSend(t, e, loginPacket(0x01, 860, "acc", "secret", true)))
	want := cat([]byte{0x14}, lstr("0\nHello"), []byte{0x64, 3},
		lstr("Account Manager"), lstr("Forgotten"), []byte{127, 0, 0, 1}, u16(7172),
		lstr("Alice"), lstr("Sul"), []byte{127, 0, 0, 17}, u16(7173),
		lstr("Zoe"), lstr("Norte"), []byte{127, 0, 0, 2}, u16(4464),
		u16(30))
	if !bytes.Equal(got, want) {
		t.Fatalf("list:\n got %x\nwant %x", got, want)
	}
	for _, name := range []string{"Zoe", "Unknown"} {
		if !strings.Contains(e.logs.String(), "Invalid server for player '"+name+"'.") {
			t.Errorf("missing warning for %q", name)
		}
	}
}

func TestWorldCatalog_EmptyLists(t *testing.T) {
	servers := loadWorldServerFixture(t)
	for _, tc := range []struct {
		name    string
		worldID uint32
		want    []byte
	}{
		{
			name:    "unknown world",
			worldID: 99,
			want: disc("This account does not contain any character yet.\n" +
				"Create a new character on the Forgotten website at http://example.org."),
		},
		{
			name:    "known world but incompatible",
			worldID: 3,
			want:    cat([]byte{0x14}, lstr("0\nHello"), []byte{0x64, 0}, u16(30)),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := newStore(sha1Acc(2, "acc", "secret", "LocalOnly"))
			e := newEnvWithDeps(t, store, nil, func(d *Deps) {
				d.Store = distributedLoginStore{store}
				d.WorldCatalog = &WorldCatalog{
					Servers: servers,
					LoadCharacters: func(id uint32) []WorldCharacter {
						return []WorldCharacter{{Name: "Player", WorldID: tc.worldID}}
					},
				}
			})
			got := decodeLogin(t, dialSend(t, e, loginPacket(0x01, 860, "acc", "secret", true)))
			if !bytes.Equal(got, tc.want) {
				t.Fatalf("reply:\n got %x\nwant %x", got, tc.want)
			}
		})
	}
}

func TestWorldCatalog_AccessRequiresLogin(t *testing.T) {
	servers := loadWorldServerFixture(t)
	store := newStore(sha1Acc(2, "acc", "secret", "LocalOnly"))
	e := newEnvWithDeps(t, store, nil, func(d *Deps) {
		d.Store = distributedLoginStore{store}
		d.WorldCatalog = &WorldCatalog{
			Servers: servers,
			LoadCharacters: func(uint32) []WorldCharacter {
				t.Error("queried catalog before the validation of the login")
				return nil
			},
		}
	})
	wantDisc(t, e, loginPacket(0x01, 860, "acc", "wrong", true), "Invalid password.")
	wantDisc(t, e, loginPacket(0x01, 859, "acc", "secret", true), ClientVersionString)
}
