// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"crypto/rand"
	"crypto/rsa"
	"database/sql"
	"encoding/binary"
	"fmt"
	"io"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/netmsg"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/testclient"
)

func TestMRWiringBootSaltAndLoopback(t *testing.T) {
	for _, version := range []int{25, 26, 27} {
		t.Run(fmt.Sprintf("DB%d", version), func(t *testing.T) {
			env := newReservedEnv(t, `
ip = "203.0.113.9"
bindOnlyGlobalAddress = false
accountManager = false
encryptionType = "sha1"
generateAccountSalt = true
useHouseDataStorage = nil
houseDataStorage = "binary-tilebased"
`)
			d, err := sql.Open("sqlite", env.dbFile)
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			seedAlice(t, d)
			execFixtureSQL(t, d,
				fmt.Sprintf("UPDATE server_config SET value=%d WHERE config='db_version'", version),
				"INSERT OR REPLACE INTO server_config (config,value) VALUES ('encryption',0)",
				"INSERT INTO accounts (id,name,password) VALUES (12,'sem-salt','nova')",
			)
			if version >= 26 {
				execFixtureSQL(t, d, "ALTER TABLE accounts ADD COLUMN salt VARCHAR(32) NOT NULL DEFAULT ''",
					"UPDATE accounts SET salt='importado', password='importadopw' WHERE id=10")
			}
			if version == 27 {
				execFixtureSQL(t, d, "CREATE TABLE tile_store (house_id INTEGER, world_id INTEGER, data BLOB NOT NULL)")
			}

			s := startMRWiringBoot(t, env)
			account := s.Store.LoadAccount(10, false)
			if !account.CheckPassword("pw", enums.ENCRYPTION_SHA1) || (account.Salt == "importado") != (version >= 26) {
				t.Fatal("the imported password stopped being valid after the startup")
			}
			generated := s.Store.LoadAccount(12, false)
			if !generated.CheckPassword("nova", enums.ENCRYPTION_SHA1) || (generated.Salt != "") != (version >= 26) {
				t.Fatal("generateAccountSalt did not arrive at the DatabaseManager")
			}
			createdID := s.Store.(persist.AccountAuth).CreateAccount("Conta Nova", "outra")
			created := s.Store.LoadAccount(uint32(createdID), false)
			if createdID == 0 || !created.CheckPassword("outra", enums.ENCRYPTION_SHA1) || (created.Salt != "") != (version >= 26) {
				t.Fatal("generateAccountSalt did not arrive at the Store")
			}
			if active := s.Store.(interface{ TileBasedHouseStorage() bool }).TileBasedHouseStorage(); active != (version == 27) {
				t.Fatalf("active tile_store = %t", active)
			}

			params := testclient.LoginParams{Account: "tester", Password: "pw", Timeout: 5 * time.Second}
			reply, err := testclient.Login(mrWiringAddr(env.ports[0]), params)
			if err != nil || reply == nil || reply.Refusal != nil || len(reply.Chars) != 1 {
				t.Fatalf("character list: %+v, %v", reply, err)
			}
			ch := reply.Chars[0]
			if ch.Name != "Alice" || ch.IP != 0x0100007F || ch.Port != uint16(env.ports[1]) {
				t.Fatalf("endpoint published on 0x64: %+v", ch)
			}
			if len(s.ServerIPs) != 1 || s.ServerIPs[0] != (ServerIP{IP: ch.IP, Mask: 0xFFFFFFFF}) {
				t.Fatalf("ServerIPs = %+v", s.ServerIPs)
			}

			params.Password = "incorreta"
			reply, err = testclient.Login(mrWiringAddr(env.ports[0]), params)
			if err != nil || reply == nil || reply.Refusal == nil || reply.Refusal.Code != 0x0A || reply.Refusal.Text != "Invalid password." {
				t.Fatalf("character list login refusal: %+v, %v", reply, err)
			}
			game, err := testclient.DialGame(mrWiringAddr(env.ports[1]), testclient.GameParams{
				Account: "tester", Password: params.Password, Character: "Alice", Timeout: 5 * time.Second,
			})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = game.Close() })
			if refusal, err := game.WaitOp(0x14, 5*time.Second); err != nil || refusal.Text != "Invalid password." {
				t.Fatalf("game login refusal: %+v, %v", refusal, err)
			}
			dialAlice(t, s, env.ports[1])
		})
	}
}

func TestMRWiringBootCustomRSA(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatal(err)
	}
	env := newReservedEnv(t, fmt.Sprintf(`
accountManager = false
rsaPrime1 = %q
rsaPrime2 = %q
rsaPrivate = %q
rsaModulus = %q
rsaPublic = %q
`, key.Primes[0].String(), key.Primes[1].String(), key.D.String(), key.N.String(), strconv.Itoa(key.E)))
	d, err := sql.Open("sqlite", env.dbFile)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	seedAlice(t, d)
	startMRWiringBoot(t, env)

	c, err := net.DialTimeout("tcp4", mrWiringAddr(env.ports[0]), 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := c.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}

	xtea := [4]uint32{1, 2, 3, 4}
	block := make([]byte, 1, netmsg.RSABlockSize)
	for _, word := range xtea {
		block = binary.LittleEndian.AppendUint32(block, word)
	}
	for _, value := range []string{"tester", "pw"} {
		block = binary.LittleEndian.AppendUint16(block, uint16(len(value)))
		block = append(block, value...)
	}
	block = block[:netmsg.RSABlockSize]
	number := new(big.Int).SetBytes(block)
	number.Exp(number, big.NewInt(int64(key.E)), key.N).FillBytes(block)
	payload := append([]byte{0x01, 2, 0, 0x5C, 0x03}, make([]byte, 12)...) // OS u16, version u16, signatures.
	payload = append(payload, block...)
	frame := binary.LittleEndian.AppendUint16(nil, uint16(4+len(payload)))
	frame = binary.LittleEndian.AppendUint32(frame, netmsg.AdlerChecksum(payload))
	if _, err := c.Write(append(frame, payload...)); err != nil {
		t.Fatal(err)
	}

	var header [2]byte
	if _, err := io.ReadFull(c, header[:]); err != nil {
		t.Fatal(err)
	}
	msg := netmsg.NewNetworkMessage()
	size := int(binary.LittleEndian.Uint16(header[:]))
	buf := msg.BodyBuffer()
	if size < 4 || size > len(buf) {
		t.Fatalf("size of the frame = %d", size)
	}
	if _, err := io.ReadFull(c, buf[:size]); err != nil {
		t.Fatal(err)
	}
	msg.SetReceived(size)
	if msg.GetU32() != netmsg.AdlerChecksum(buf[4:size]) {
		t.Fatal("Invalid Adler")
	}
	if err := msg.XTEADecrypt(xtea); err != nil {
		t.Fatal(err)
	}
	if op := msg.GetU8(); op != 0x14 {
		t.Fatalf("initial opcode = %#x, expected MOTD", op)
	}
	_ = msg.GetString()
	if msg.GetU8() != 0x64 || msg.GetU8() != 1 || msg.GetString() != "Alice" || msg.Overrun() {
		t.Fatal("Alice did not appear in the list using the key Custom RSA")
	}
}

func TestMRWiringBootLua(t *testing.T) {
	ref := refRoot(t)
	env := newReservedEnv(t, "saveGlobalStorage = true\n")
	linkDatapackForLoginRevision(t, env.dir, ref)
	lib := filepath.Join(env.dir, "data", "lib")
	if err := os.Remove(lib); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(lib, 0o755); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(ref, "data", "lib")
	entries, err := os.ReadDir(source)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if err := os.Symlink(filepath.Join(source, entry.Name()), filepath.Join(lib, entry.Name())); err != nil {
			t.Fatal(err)
		}
	}
	// Capture the native binding before 050-function.lua redefines isInArray.
	if err := os.WriteFile(filepath.Join(lib, "000-0-mr.lua"), []byte("mrNativeIsInArray = isInArray\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(env.dir)
	d, err := sql.Open("sqlite", env.dbFile)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	seedAlice(t, d)
	s := startMRWiringBoot(t, env)
	dialAlice(t, s, env.ports[1])

	in := s.Scripts.TalkActions.Interface()
	run := func(code string) bool {
		return removedOnQueue(t, s, func() bool { return in.LoadBuffer(code) })
	}
	if !run(`
assert(mrNativeIsInArray({"AlIce"}, "alice"))
assert(not mrNativeIsInArray({"AlIce"}, "alice", true))
local channels = getChannelList()
local found = false
for _, c in ipairs(channels) do
    if c.name == "Game-Chat" then
        assert(c.id == 5 and c.level == 2 and type(c.flags) == "number")
        found = true
    end
end
assert(found and #getGroupList() > 0)
local cid = getCreatureByName("Alice")
assert(getPlayerClientVersion(cid) == 860 and getPlayerOperatingSystem(cid) == 2)
assert(type(getCreatureStorageList(cid)) == "table")
assert(setGlobalStorageValue(88773, "boot"))
assert(mrNativeIsInArray(getStorageList(), "88773", true))
assert(doCreatureSetStorage(cid, 10, "numeric"))
assert(doCreatureSetStorage(cid, "01", "literal"))
assert(doCreatureSetStorage(cid, "-1", "signed"))
assert(doSetStorage("01", "world literal"))
local creatureKeys = {}
for _, key in ipairs(getCreatureStorageList(cid)) do
    if key == "10" or key == "-1" or key == "01" then
        creatureKeys[#creatureKeys + 1] = key
    end
end
assert(table.concat(creatureKeys, ",") == "10,-1,01")
assert(table.concat(getStorageList(), ",") == "88773,01")
assert(db.connected() and db.tableExists("accounts"))
assert(db.query("CREATE TABLE mr_lua_probe (id INTEGER)"))
`) {
		out := env.out.String()
		if i := strings.LastIndex(out, "Description:"); i >= 0 {
			out = out[i:]
		}
		t.Fatalf("the Boot Lua APIs failed: %s", out)
	}
	if !removedOnQueue(t, s, func() bool {
		return slices.Contains(host{s: s}.GlobalStorageList(), persist.StorageEntry{Key: persist.NumericStorageKey(88773), Value: "boot"})
	}) {
		t.Fatal("the World did not see the global storage written by the Lua")
	}
	if !run(`doSaveServer(false)`) || !removedOnQueue(t, s, func() bool { return true }) {
		t.Fatal("Lua could not queue the world save")
	}
	if err := s.Game.WaitForWorldPersistence(); err != nil {
		t.Fatal(err)
	}
	var playerValue, globalValue string
	if err := d.QueryRow(`SELECT s.value FROM otz_player_storage_text s JOIN players p ON s.player_id=p.id WHERE p.name=? AND s.key=?`, "Alice", []byte("01")).Scan(&playerValue); err != nil || playerValue != "literal" {
		t.Fatalf("saved player literal = %q, err = %v", playerValue, err)
	}
	if err := d.QueryRow(`SELECT value FROM otz_global_storage_text WHERE world_id=? AND key=?`, 0, []byte("01")).Scan(&globalValue); err != nil || globalValue != "world literal" {
		t.Fatalf("saved global literal = %q, err = %v", globalValue, err)
	}
	if run(`
assert(db.transBegin())
assert(db.query("INSERT INTO mr_lua_probe VALUES (1)"))
error("intentional Lua error")
`) {
		t.Fatal("the Lua call should fail")
	}
	if !run(`
assert(db.transBegin())
assert(db.query("INSERT INTO mr_lua_probe VALUES (2)"))
`) {
		t.Fatal("the output with error retained the transaction")
	}
	if !run(`
assert(db.transBegin())
assert(not db.storeQuery("SELECT id FROM mr_lua_probe"))
assert(db.query("INSERT INTO mr_lua_probe VALUES (3)"))
assert(db.transCommit())
assert(db.storeQuery("SELECT id FROM mr_lua_probe WHERE id = 3"))
`) {
		t.Fatal("the Boot left one transaction open or did not confirm the explicit commit")
	}
	if !run(fmt.Sprintf(`
local account = 10
assert(not isAccountBanished(account))
assert(db.transBegin())
local query = "INSERT INTO bans (type, value, expires, added, comment) VALUES (%d, " .. account .. ", 0, 0, '')"
assert(db.query(query))
assert(isAccountBanished(account))
assert(db.transRollback())
assert(not isAccountBanished(account))
`, persist.BanAccount)) {
		t.Fatal("the Store did not query the ban in the transaction Lua or the rollback did not undo it")
	}
}

func startMRWiringBoot(t *testing.T, env *testEnv) *Server {
	t.Helper()
	s, done := startRun(t, env)
	t.Cleanup(func() {
		s.Close()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(5 * time.Second):
			t.Error("Run did not end")
		}
	})
	return s
}

func mrWiringAddr(port int) string {
	return net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
}
