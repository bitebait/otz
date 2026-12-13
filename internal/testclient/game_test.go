// SPDX-License-Identifier: GPL-3.0-or-later

package testclient_test

import (
	"context"
	"encoding/binary"
	"errors"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/testclient"
	"github.com/bitebait/otz/internal/world"
)

// errPeekUnsupported is returned where the socket has no non-consuming queue probe.
var errPeekUnsupported = errors.New("socket queue probe is not available")

func TestGame_MonsterNameAfterReload(t *testing.T) {
	f := newFixture(t)
	alicePos, bobPos := position.New(110, 105, 7), position.New(110, 106, 7)
	start, moved := position.New(111, 105, 7), position.New(112, 105, 7)
	f.addPlayer(t, 10, "Alice", alicePos)
	f.addPlayer(t, 11, "Bob", bobPos)

	dir := t.TempDir()
	index := filepath.Join(dir, "monsters.xml")
	file := filepath.Join(dir, "probe.xml")
	requireOK(t, os.WriteFile(index, []byte(`<monsters><monster name="Probe" file="probe.xml"/></monsters>`), 0600))
	requireOK(t, os.WriteFile(file, []byte(`<monster name="Bronze Probe" nameDescription="a bronze probe" speed="0">
		<health now="30" max="50"/><look type="21"/><flags><flag hostile="0"/></flags>
	</monster>`), 0600))
	catalog, warnings, err := datapack.LoadMonsters(index, f.catalog)
	requireOK(t, err)
	if len(warnings) != 0 {
		t.Fatalf("initial catalog: %v", warnings)
	}
	var id uint32
	var monster *world.Creature
	f.onQueue(t, func() {
		f.game.SetMonsterCatalog(catalog)
		id, _ = f.game.CreateMonster("Probe", start, false, false)
		monster = f.game.CreatureByID(id)
	})
	if monster == nil {
		t.Fatal("monster of the probe did not enter the map")
	}

	alice := f.dial(t, f.gameAddr, "Alice", "pw")
	enter(t, alice, alicePos)
	known := alice.V.Creatures[id]
	if known == nil || known.Name != "Bronze Probe" || known.Health != 60 || alice.V.CreaturePos[id] != start {
		t.Fatalf("initial presentation of %d for Alice: %+v", id, known)
	}

	requireOK(t, os.WriteFile(file, []byte(`<monster name="Silver Probe" nameDescription="a silver probe" speed="0">
		<health now="70" max="80"/><look type="21"/><flags><flag hostile="0" hidename="1"/></flags>
	</monster>`), 0600))
	var reloaded *datapack.Monsters
	var sameInstance bool
	var health, maxHealth int32
	f.onQueue(t, func() {
		reloaded, warnings, err = catalog.Reload(index, f.catalog, datapack.MonsterOptions{})
		if err != nil {
			return
		}
		f.game.SetMonsterCatalog(reloaded)
		sameInstance = f.game.CreatureByID(id) == monster
		health, maxHealth = monster.Health(), monster.MaxHealth()
	})
	requireOK(t, err)
	if typ := reloaded.Get("Probe"); len(warnings) != 0 || typ == nil || typ.ID != catalog.Get("Probe").ID ||
		typ.Name != "Silver Probe" || typ.NameDescription != "a silver probe" || !typ.HideName {
		t.Fatalf("probe type reload: %+v, warnings %v", typ, warnings)
	}
	if !sameInstance || health != 30 || maxHealth != 50 {
		t.Errorf("instance after reload: same=%t, health=%d/%d, expected 30/50", sameInstance, health, maxHealth)
	}

	requireOK(t, alice.Look(start, 0, 1))
	look := wait(t, alice, 0xB4, func(e testclient.Event) bool { return e.Class == byte(enums.MSG_INFO_DESCR) })
	if look.Text != "You see a silver probe." {
		t.Errorf("look after reload: %q, expected %q", look.Text, "You see a silver probe.")
	}

	var moveResult enums.ReturnValue
	f.onQueue(t, func() { moveResult = f.game.TeleportThing(monster, nil, moved, false, false) })
	if moveResult != enums.RET_NOERROR {
		t.Fatalf("move to present the monster again: %v", moveResult)
	}
	wait(t, alice, 0x6C, func(e testclient.Event) bool { return e.Pos == start && e.ID == id })
	wait(t, alice, 0x6A, func(e testclient.Event) bool { return e.Pos == moved && e.Thing != nil && e.Thing.Creature == id })
	// 0x62 reuses the known entry. 0x61 replaces it even for the same ID.
	if got := alice.V.Creatures[id]; got != known || known.Name != "Bronze Probe" || known.Health != 60 {
		t.Errorf("0x62 for Alice: %+v, expected the original entry with name and health previous", got)
	}

	bob := f.dial(t, f.gameAddr, "Bob", "pw")
	enter(t, bob, bobPos)
	if got := bob.V.Creatures[id]; got == nil || got.Name != "Silver Probe" || got.Health != 60 || bob.V.CreaturePos[id] != moved {
		t.Errorf("0x61 for Bob: %+v, expected Silver Probe with the same ID %d and health 60%%", got, id)
	}

	requireOK(t, bob.Logout())
	requireOK(t, bob.ExpectClosed(waitTime))
	requireOK(t, alice.Logout())
	requireOK(t, alice.ExpectClosed(waitTime))
}

func TestOnFrameReadUsesThisReadLength(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()
	frames := [][]byte{{0x1E}, {0x14, 2, 0, 'a', 'b'}}
	go func() {
		for _, body := range frames {
			frame := make([]byte, 2+len(body))
			binary.LittleEndian.PutUint16(frame, uint16(len(body)))
			copy(frame[2:], body)
			if _, err := server.Write(frame); err != nil {
				return
			}
		}
	}()
	var wires []uint16
	var empty bool
	g := testclient.SessionWith(client, testclient.GameParams{Timeout: time.Second, NoPong: true, OnFrameRead: func(wire uint16, evs []testclient.Event) {
		if len(evs) == 0 {
			empty = true
		}
		wires = append(wires, wire)
	}})
	for i := 0; i < len(frames); i++ {
		if _, err := g.Recv(); err != nil {
			t.Fatal(err)
		}
	}
	if empty || len(wires) != 2 || wires[0] != 3 || wires[1] != 7 {
		t.Fatalf("wire lengths = %v empty=%v", wires, empty)
	}
}

func TestBufferedCountsKernelBytesAfterReadDeadline(t *testing.T) {
	client, server := tcpPair(t)
	payload := []byte{0x02, 0x00, 0x01}
	if got, err := peekQueued(client); err != nil || got != 0 {
		if errors.Is(err, errPeekUnsupported) {
			t.Skip(err.Error())
		}
		t.Fatalf("empty queue = %d, err = %v", got, err)
	}
	game := testclient.SessionConn(client, time.Second)
	if n := game.Buffered(); n != 0 {
		t.Fatalf("buffered = %d, want 0", n)
	}
	if err := client.SetReadDeadline(time.Unix(0, 1)); err != nil {
		t.Fatal(err)
	}
	if n := game.Buffered(); n != 0 {
		t.Fatalf("buffered after deadline = %d, want 0", n)
	}
	if err := client.SetReadDeadline(time.Time{}); err != nil {
		t.Fatal(err)
	}
	if _, err := server.Write(payload); err != nil {
		t.Fatal(err)
	}
	waitRecvQueue(t, client, len(payload))
	if err := client.SetReadDeadline(time.Unix(0, 1)); err != nil {
		t.Fatal(err)
	}
	if n := game.Buffered(); n != len(payload) {
		t.Fatalf("buffered = %d, want %d", n, len(payload))
	}
}

func tcpPair(t *testing.T) (client, server net.Conn) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	accepted := make(chan net.Conn, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		accepted <- c
	}()
	client, err = net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	select {
	case server = <-accepted:
	case <-time.After(2 * time.Second):
		t.Fatal("accept did not return")
	}
	t.Cleanup(func() { _ = server.Close() })
	if tcp, ok := server.(*net.TCPConn); ok {
		_ = tcp.SetNoDelay(true)
	}
	return client, server
}

func waitRecvQueue(t *testing.T, c net.Conn, n int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	deadline, _ := ctx.Deadline()
	for {
		got, err := peekQueued(c)
		if err != nil {
			t.Fatal(err)
		}
		if got >= n {
			return
		}
		if !time.Now().Before(deadline) {
			t.Fatalf("queued = %d, want %d", got, n)
		}
		runtime.Gosched()
	}
}
