// SPDX-License-Identifier: GPL-3.0-or-later

package protologin

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"net"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/dispatch"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/netmsg"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/server"
	"github.com/bitebait/otz/internal/server/servertest"
	"github.com/bitebait/otz/internal/textlog"
	"github.com/bitebait/otz/internal/tools"
	"github.com/bitebait/otz/internal/world"
)

// The embedded nil store catches unexpected calls.
type fakeStore struct {
	LoginStore
	mu       sync.Mutex
	byName   map[string]persist.Account
	byID     map[uint32]persist.Account
	ipBanned bool
	ban      *persist.BanRecord
	immune   bool
	names    map[uint32]string
	removed  []persist.Account
	lookups  []string
}

func newStore(accs ...persist.Account) *fakeStore {
	s := &fakeStore{byName: map[string]persist.Account{}, byID: map[uint32]persist.Account{}, names: map[uint32]string{}}
	for _, a := range accs {
		s.byName[a.Name] = a
		s.byID[a.Number] = a
	}
	return s
}

func (s *fakeStore) GetAccountID(name string) (uint32, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lookups = append(s.lookups, name)
	a, ok := s.byName[name]
	return a.Number, ok
}
func (s *fakeStore) LoadAccount(id uint32, preLoad bool) persist.Account {
	if preLoad {
		panic("LoadAccount(preLoad=true) is not what login uses")
	}
	return s.byID[id]
}
func (s *fakeStore) RemovePremium(a persist.Account) {
	s.mu.Lock()
	s.removed = append(s.removed, a)
	s.mu.Unlock()
}
func (s *fakeStore) IsIPBanished(ip, mask uint32) bool {
	if mask != persist.MaskAll {
		panic("IP mask other than MaskAll")
	}
	return s.ipBanned
}
func (s *fakeStore) GetBanData(b persist.BanRecord) (persist.BanRecord, bool) {
	if s.ban != nil && b.Type == persist.BanAccount && b.Value == s.ban.Value {
		return *s.ban, true
	}
	return persist.BanRecord{}, false
}
func (s *fakeStore) HasFlag(account uint32, f enums.PlayerFlags) bool {
	return s.immune && f == enums.PlayerFlag_CannotBeBanned
}
func (s *fakeStore) GetNameByGUID(guid uint32, multiworld bool) (string, bool) {
	if !multiworld {
		panic("login requires multiworld=true")
	}
	n, ok := s.names[guid]
	return n, ok
}

type syncBuf struct {
	mu   sync.Mutex
	b    bytes.Buffer
	note chan struct{}
}

func newSyncBuf() *syncBuf {
	return &syncBuf{note: make(chan struct{}, 1)}
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n, err := s.b.Write(p)
	select {
	case s.note <- struct{}{}:
	default:
	}
	return n, err
}
func (s *syncBuf) String() string { s.mu.Lock(); defer s.mu.Unlock(); return s.b.String() }

type cfgSet func(c *config.Config) *config.Config

func str(k config.StringKey, v string) cfgSet {
	return func(c *config.Config) *config.Config { n, _ := c.WithString(k, v); return n }
}
func num(k config.NumberKey, v int32) cfgSet {
	return func(c *config.Config) *config.Config { n, _ := c.WithNumber(k, v); return n }
}
func flag(k config.BoolKey, v bool) cfgSet {
	return func(c *config.Config) *config.Config { n, _ := c.WithBool(k, v); return n }
}

var baseSets = []cfgSet{
	str(config.ServerName, "Forgotten"), str(config.Url, "http://example.org"), str(config.Motd, "Hello"),
	num(config.GamePort, 7172), num(config.Encryption, config.EncryptionSHA1),
}

type env struct {
	m     *server.Manager
	net   *servertest.Network
	addr  string
	store *fakeStore
	board *world.StatusBoard
	logs  *syncBuf
	ips   []IPMask
	cfg   *config.Holder // Update the config holder as /reload config would.
}

func ip4(a, b, c, d byte) uint32 { return uint32(a) | uint32(b)<<8 | uint32(c)<<16 | uint32(d)<<24 }

const loopbackIP = 0x0100007F

func newEnv(t *testing.T, store *fakeStore, ips []IPMask, sets ...cfgSet) *env {
	t.Helper()
	return newEnvWithDeps(t, store, ips, nil, sets...)
}

func newEnvWithDeps(t *testing.T, store *fakeStore, ips []IPMask, change func(*Deps), sets ...cfgSet) *env {
	t.Helper()
	cfg := &config.Config{}
	for _, s := range append(append([]cfgSet(nil), baseSets...), sets...) {
		cfg = s(cfg)
	}
	netw := servertest.New()
	e := &env{store: store, board: world.NewStatusBoard(time.Now()), logs: newSyncBuf(), ips: ips, cfg: config.NewHolder(cfg), net: netw}
	e.board.SetState(world.GAMESTATE_NORMAL)
	lg := textlog.New(textlog.Options{Console: e.logs})
	rsa := netmsg.DefaultRSA()
	e.m = server.NewManager(server.Options{
		Log: lg, PoisonRecv: true,
		Listen: func(netip.AddrPort) (net.Listener, error) {
			return netw.Listen(netip.MustParseAddr("127.0.0.1"))
		},
	})
	d := Deps{Store: store, Status: e.board, Config: e.cfg, RSA: rsa, Log: lg, ServerIPs: ips,
		Now: func() time.Time { return time.Unix(1767268800, 0) }}
	if change != nil {
		change(&d)
	}
	ipl := []netip.Addr{netip.MustParseAddr("127.0.0.1")}
	for _, svc := range []server.Service{
		NewService(d),
		NewOldLoginService(OldDeps{Status: e.board, RSA: rsa, Log: lg}),
		NewOldGameService(OldDeps{Status: e.board, RSA: rsa, Log: lg}),
	} {
		if err := e.m.Add(svc, 7171, ipl); err != nil {
			t.Fatal(err)
		}
	}
	e.addr = e.m.Addrs()[0].String()
	t.Cleanup(func() { e.m.Stop(); e.m.Wait() })
	return e
}

var testKey = [4]uint32{0x11111111, 0x22222222, 0x33333333, 0x44444444}

func lstr(s string) []byte   { return append([]byte{byte(len(s)), byte(len(s) >> 8)}, s...) }
func u16(v uint16) []byte    { return []byte{byte(v), byte(v >> 8)} }
func u32(v uint32) []byte    { var b [4]byte; binary.LittleEndian.PutUint32(b[:], v); return b[:] }
func cat(p ...[]byte) []byte { return bytes.Join(p, nil) }

// The first frame leaves the service ID and version outside RSA.
func loginPacket(protoID byte, version uint16, name, pass string, adler bool) []byte {
	return loginPacketWithCredentials(protoID, version, cat(lstr(name), lstr(pass)), adler)
}

func loginPacketWithCredentials(protoID byte, version uint16, credentials []byte, adler bool) []byte {
	plain := make([]byte, 128)
	off := 1
	for _, k := range testKey {
		binary.LittleEndian.PutUint32(plain[off:], k)
		off += 4
	}
	copy(plain[off:], credentials)
	netmsg.DefaultRSA().EncryptPublic(plain)
	body := cat([]byte{protoID, 0x02, 0x00}, u16(version), make([]byte, 12), plain)
	if adler {
		body = cat(u32(netmsg.AdlerChecksum(body)), body)
	}
	return cat(u16(uint16(len(body))), body)
}

func dialSend(t *testing.T, e *env, pkt []byte) []byte {
	t.Helper()
	c, err := e.net.Dial(e.addr, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(3 * time.Second))
	if _, err := c.Write(pkt); err != nil {
		t.Fatal(err)
	}
	out, err := io.ReadAll(c)
	if err != nil {
		t.Fatalf("reading the reply: %v", err)
	}
	return out
}

func decodeLogin(t *testing.T, data []byte) []byte {
	t.Helper()
	if len(data) < 6 {
		t.Fatalf("short reply: %x", data)
	}
	n := int(binary.LittleEndian.Uint16(data))
	if n != len(data)-2 {
		t.Fatalf("external size %d, received %d", n, len(data)-2)
	}
	if got, want := binary.LittleEndian.Uint32(data[2:]), netmsg.AdlerChecksum(data[6:]); got != want {
		t.Fatalf("Adler %#x, expected %#x", got, want)
	}
	return decrypt(t, data[6:])
}

func decrypt(t *testing.T, enc []byte) []byte {
	t.Helper()
	if len(enc) == 0 || len(enc)%8 != 0 {
		t.Fatalf("ciphered part of %d bytes", len(enc))
	}
	buf := append([]byte(nil), enc...)
	netmsg.XTEADecryptBlocks(buf, testKey)
	inner := int(binary.LittleEndian.Uint16(buf))
	if inner > len(buf)-2 {
		t.Fatalf("internal size %d > %d", inner, len(buf)-2)
	}
	return buf[2 : 2+inner]
}

func disc(text string) []byte { return cat([]byte{0x0A}, lstr(text)) }

func wantDisc(t *testing.T, e *env, pkt []byte, text string) {
	t.Helper()
	got := decodeLogin(t, dialSend(t, e, pkt))
	if want := disc(text); !bytes.Equal(got, want) {
		t.Fatalf("reply:\n got %q\nwant %q", got, want)
	}
}

func sha1Acc(num uint32, name, pass string, chars ...string) persist.Account {
	return persist.Account{Number: num, Name: name, Password: tools.Encrypt(pass, enums.ENCRYPTION_SHA1, false),
		PremiumDays: 30, Characters: chars}
}

func wantLoginBytes(t *testing.T, e *env, pkt []byte, name string, want []byte) {
	t.Helper()
	if got := decodeLogin(t, dialSend(t, e, pkt)); !bytes.Equal(got, want) {
		t.Fatalf("%s:\n got %x\nwant %x", name, got, want)
	}
}

func TestCharacterListBytes(t *testing.T) {
	st := newStore(sha1Acc(2, "acc", "secret", "Alice", "Bob"))
	// The exact match misses loopback. The second mask matches any address.
	ips := []IPMask{{ip4(1, 2, 3, 4), 0xFFFFFFFF}, {ip4(5, 6, 7, 8), 0}}
	e := newEnv(t, st, ips, flag(config.OnOrOffCharlist, true))
	e.board.SetMotdID(7)
	e.board.SetPlayers([]world.PlayerInfo{{Name: "bob", Level: 5}})

	wantLoginBytes(t, e, loginPacket(0x01, 860, "acc", "secret", true), "list", cat([]byte{0x14}, lstr("7\nHello"), []byte{0x64, 2},
		lstr("Alice"), lstr("Offline"), u32(ip4(5, 6, 7, 8)), u16(7172),
		lstr("Bob"), lstr("Online"), u32(ip4(5, 6, 7, 8)), u16(7172),
		u16(30)))
	if len(st.removed) != 1 || st.removed[0].Number != 2 {
		t.Fatalf("RemovePremium = %+v", st.removed)
	}
}

func TestCharacterListNamesAndFreePremium(t *testing.T) {
	st := newStore(sha1Acc(2, "acc", "secret", "Alice"))
	e := newEnv(t, st, nil, flag(config.FreePremium, true), str(config.Ip, "192.0.2.1"))
	wantLoginBytes(t, e, loginPacket(0x01, 860, "acc", "secret", true), "list", cat([]byte{0x14}, lstr("0\nHello"), []byte{0x64, 1},
		lstr("Alice"), lstr("Forgotten"), u32(ip4(192, 0, 2, 1)), u16(7172), u16(65535)))
}

func TestAccountManagerList(t *testing.T) {
	st := newStore(
		persist.Account{Number: 2, Name: "acc", Password: "secret", PremiumDays: 3, Characters: []string{"Alice"}},
		persist.Account{Number: 1, Name: "1", Password: "1"},
	)
	e := newEnv(t, st, []IPMask{{ip4(7, 7, 7, 7), 0}}, flag(config.AccountManager, true), num(config.Encryption, 0))

	wantLoginBytes(t, e, loginPacket(0x01, 860, "acc", "secret", true), "acc", cat([]byte{0x14}, lstr("0\nHello"), []byte{0x64, 2},
		lstr("Account Manager"), lstr("Forgotten"), u32(ip4(7, 7, 7, 7)), u16(7172),
		lstr("Alice"), lstr("Forgotten"), u32(ip4(7, 7, 7, 7)), u16(7172), u16(3)))

	// An empty account uses the built-in Account Manager credentials.
	wantLoginBytes(t, e, loginPacket(0x01, 860, "", "", true), "account 1", cat([]byte{0x14}, lstr("0\nHello"), []byte{0x64, 0}, u16(0)))
	if st.lookups[len(st.lookups)-1] != "1" {
		t.Fatalf("GetAccountID called with %q", st.lookups[len(st.lookups)-1])
	}
}

func TestRefusals(t *testing.T) {
	st := newStore(sha1Acc(2, "acc", "secret", "Alice"), persist.Account{Number: 3, Name: "empty", Password: tools.Encrypt("pw", enums.ENCRYPTION_SHA1, false)})
	e := newEnv(t, st, nil)
	pkt := func(version uint16, name, pass string) []byte { return loginPacket(0x01, version, name, pass, true) }

	t.Run("wrong password", func(t *testing.T) { wantDisc(t, e, pkt(860, "acc", "wrong"), "Invalid password.") })
	t.Run("missing account", func(t *testing.T) { wantDisc(t, e, pkt(860, "nobody", "x"), "Invalid account name.") })
	t.Run("empty name without account manager", func(t *testing.T) { wantDisc(t, e, pkt(860, "", ""), "Invalid account name.") })
	t.Run("version", func(t *testing.T) {
		wantDisc(t, e, pkt(861, "acc", "secret"), "Only clients with protocol 8.6 allowed!")
		wantDisc(t, e, pkt(859, "acc", "secret"), "Only clients with protocol 8.6 allowed!")
	})
	t.Run("without characters", func(t *testing.T) {
		wantDisc(t, e, pkt(860, "empty", "pw"),
			"This account does not contain any character yet.\nCreate a new character on the Forgotten website at http://example.org.")
	})
	t.Run("banned IP", func(t *testing.T) {
		st.ipBanned = true
		defer func() { st.ipBanned = false }()
		wantDisc(t, e, pkt(860, "acc", "secret"), "Your IP is banished!")
	})
	t.Run("game states", func(t *testing.T) {
		for state, text := range map[world.GameState]string{
			world.GAMESTATE_STARTUP:  "Server is just starting up, please wait.",
			world.GAMESTATE_INIT:     "Server is just starting up, please wait.",
			world.GAMESTATE_MAINTAIN: "Server is under maintenance, please re-connect in a while.",
		} {
			e.board.SetState(state)
			wantDisc(t, e, pkt(860, "acc", "secret"), text)
		}
		e.board.SetState(world.GAMESTATE_CLOSED)
		if got := decodeLogin(t, dialSend(t, e, pkt(860, "acc", "secret"))); got[0] != 0x14 {
			t.Fatalf("CLOSED: %x", got)
		}
		e.board.SetState(world.GAMESTATE_SHUTDOWN)
		if got := dialSend(t, e, pkt(860, "acc", "secret")); len(got) != 0 {
			t.Fatalf("SHUTDOWN replied %x", got)
		}
		e.board.SetState(world.GAMESTATE_NORMAL)
	})
}

func TestTooManyAttemptsFromOtherProtocol(t *testing.T) {
	st := newStore(sha1Acc(2, "acc", "secret", "Alice"))
	e := newEnv(t, st, nil)
	pkt := loginPacket(0x01, 860, "acc", "secret", true)
	for i := 0; i < 4; i++ {
		e.m.AddAttempt(loopbackIP, 0x0A, false)
	}
	wantDisc(t, e, pkt, "Too many connections attempts from your IP address, please try again later.")
	e.m.SetLimits(server.Limits{LoginTries: 0})
	if got := decodeLogin(t, dialSend(t, e, pkt)); got[0] != 0x14 {
		t.Fatalf("with loginTries 0: %x", got)
	}
}

func TestWrongPasswordCountsAttempt(t *testing.T) {
	st := newStore(sha1Acc(2, "acc", "secret", "Alice"))
	e := newEnv(t, st, nil)
	for i := 0; i < 4; i++ {
		wantDisc(t, e, loginPacket(0x01, 860, "acc", "bad", true), "Invalid password.")
	}
	// Failures carry a protocol ID and can block attempts from another protocol.
	if !e.m.IsDisabled(loopbackIP, 0x0A) {
		t.Fatal("the failures of password should count in AddAttempt")
	}
}

func TestAccountBanTexts(t *testing.T) {
	st := newStore(sha1Acc(2, "acc", "secret", "Alice"))
	e := newEnv(t, st, nil)
	pkt := loginPacket(0x01, 860, "acc", "secret", true)

	st.names[5] = "Gamemaster"
	// The ban text uses the process zone, so the expected clock is formatted the same way.
	addedAt := time.Unix(1767268800, 0).Format("02 Jan 2006, 15:04:05")
	liftedAt := time.Unix(1767355200, 0).Format("02 Jan 2006, 15:04:05")
	st.ban = &persist.BanRecord{Type: persist.BanAccount, Value: 2, AdminID: 5, Reason: 4, Action: enums.ACTION_BANISHMENT,
		Added: 1767268800, Expires: 1767355200, Comment: "bad words"}
	wantDisc(t, e, pkt, "Your account has been banished at:\n"+addedAt+" by: Gamemaster,\nfor the following reason:\n"+
		"Offensive Statement.\nThe action taken was:\nBanishment.\nThe comment given was:\nbad words.\n"+
		"Your banishment will be lifted at:\n"+liftedAt+".")

	st.ban = &persist.BanRecord{Type: persist.BanAccount, Value: 2, Reason: 13, Action: enums.ACTION_DELETION, Added: 1767268800, Expires: -1}
	wantDisc(t, e, pkt, "Your account has been deleted at:\n"+addedAt+" by: Automatic deletion,\nfor the following reason:\n"+
		"Hacking.\nThe action taken was:\nDeletion.\nThe comment given was:\n.\nYour account won't be undeleted..")

	st.ban = &persist.BanRecord{Type: persist.BanAccount, Value: 2, Reason: 99, Action: enums.ACTION_NOTATION, Added: 1767268800, Expires: 1767355200, Comment: "c"}
	wantDisc(t, e, pkt, "Your account has been banished at:\n"+addedAt+" by: Automatic banishment,\nfor the following reason:\n"+
		"Unknown Reason.\nThe action taken was:\nNotation.\nThe comment given was:\nc.\nYour banishment will be lifted at:\n"+liftedAt+".")

	st.ban = &persist.BanRecord{Type: persist.BanAccount, Value: 2, AdminID: 77, Reason: 0, Action: enums.ACTION_BANFINAL, Added: 1767268800, Expires: 1767355200}
	wantDisc(t, e, pkt, "Your account has been banished at:\n"+addedAt+" by: Automatic ,\nfor the following reason:\n"+
		"Offensive Name.\nThe action taken was:\nBanishment + Final Warning.\nThe comment given was:\n.\nYour banishment will be lifted at:\n"+liftedAt+".")

	st.immune = true
	if got := decodeLogin(t, dialSend(t, e, pkt)); got[0] != 0x14 {
		t.Fatalf("account immune to ban: %x", got)
	}
}

func TestCastWithoutList(t *testing.T) {
	st := newStore(persist.Account{Number: 1, Name: "x", Password: "p"})
	e := newEnv(t, st, nil, flag(config.EnableCast, true))
	wantDisc(t, e, loginPacket(0x01, 860, "", "", true), "Currently there are no casts available.")
}

func loginQueue(t *testing.T) *dispatch.Queue {
	t.Helper()
	q := dispatch.New(dispatch.Options{})
	done := make(chan struct{})
	go func() { q.Run(); close(done) }()
	t.Cleanup(func() { q.Shutdown(); <-done })
	return q
}

func TestCastCharacterList(t *testing.T) {
	q := loginQueue(t)
	var resolved atomic.Int32
	st := newStore(persist.Account{Number: 1, PremiumDays: 20})
	e := newEnvWithDeps(t, st, []IPMask{{IP: loopbackIP}}, func(d *Deps) {
		d.Queue = q
		d.CastListForPassword = func(password string) []world.CastInfo {
			if password == "empty" {
				return nil
			}
			return []world.CastInfo{
				{Name: "Uma", Viewers: 0},
				{Name: "Clone", Viewers: 1, PasswordProtected: password != "primeira"},
				{Name: "Clone", Viewers: 2, PasswordProtected: password != "segunda"},
			}
		}
		d.LoginMOTD = func() (int32, string) {
			if !q.OnQueue() {
				t.Error("MOTD of cast resolved outside of the queue")
			}
			resolved.Add(1)
			return -7, "Cast MOTD"
		}
	}, flag(config.EnableCast, true), flag(config.AccountManager, true))
	ipPort := []byte{127, 0, 0, 1, 0x04, 0x1C}
	for _, tc := range []struct{ pass, first, second string }{
		{"", "* 1 viewer", "* 2 viewers"}, {"errada", "* 1 viewer", "* 2 viewers"},
		{"primeira", "1 viewer", "* 2 viewers"}, {"segunda", "* 1 viewer", "2 viewers"},
	} {
		want := cat([]byte{0x14}, lstr("-7\nCast MOTD"), []byte{0x64, 3}, lstr("Uma"), lstr("0 viewer"), ipPort,
			lstr("Clone"), lstr(tc.first), ipPort, lstr("Clone"), lstr(tc.second), ipPort, []byte{20, 0})
		got := decodeLogin(t, dialSend(t, e, loginPacket(1, 860, "", tc.pass, true)))
		if !bytes.Equal(got, want) {
			t.Fatalf("list of casts: %x, expected %x", got, want)
		}
	}
	wantDisc(t, e, loginPacket(1, 860, "", "empty", true), "Currently there are no casts available.")
	if got := resolved.Load(); got != 4 {
		t.Fatalf("expected one resolution by accepted list: %d", got)
	}
}

func TestBadRSAClosesQuietly(t *testing.T) {
	e := newEnv(t, newStore(), nil)
	body := cat([]byte{0x01, 0x02, 0x00}, u16(860), make([]byte, 12), make([]byte, 127))
	body = cat(u32(netmsg.AdlerChecksum(body)), body)
	if got := dialSend(t, e, cat(u16(uint16(len(body))), body)); len(got) != 0 {
		t.Fatalf("replied %x", got)
	}
	waitLog(t, e, "[Warning - Protocol::RSA_decrypt] Not valid packet size (IP: 127.0.0.1)")

	plain := make([]byte, 128)
	plain[0] = 1
	netmsg.DefaultRSA().EncryptPublic(plain)
	body = cat([]byte{0x01, 0x02, 0x00}, u16(860), make([]byte, 12), plain)
	body = cat(u32(netmsg.AdlerChecksum(body)), body)
	if got := dialSend(t, e, cat(u16(uint16(len(body))), body)); len(got) != 0 {
		t.Fatalf("replied %x", got)
	}
	waitLog(t, e, "[Warning - Protocol::RSA_decrypt] First byte != 0 (IP: 127.0.0.1)")
}

func testWaitDeadline(t *testing.T) <-chan time.Time {
	t.Helper()
	return servertest.Deadline(t)
}

func waitLog(t *testing.T, e *env, text string) {
	t.Helper()
	deadline := testWaitDeadline(t)
	for {
		if strings.Contains(e.logs.String(), text) {
			return
		}
		select {
		case <-e.logs.note:
		case <-deadline:
			t.Fatalf("log without %q:\n%s", text, e.logs.String())
		}
	}
}

// An Adler mismatch routes the frame to the legacy service.
func TestOldProtocols(t *testing.T) {
	e := newEnv(t, newStore(), nil)
	text := "Only clients with protocol 8.6 allowed!"

	// Legacy services return encrypted replies without checksums.
	for _, id := range []byte{0x01, 0x0A} {
		got := dialSend(t, e, loginPacket(id, 860, "x", "y", false))
		if want := disc(text); !bytes.Equal(decrypt(t, got), want) {
			t.Fatalf("id %#x: %q", id, got)
		}
	}
	// Version 760 and earlier receive a plaintext refusal before RSA.
	got := dialSend(t, e, loginPacket(0x01, 760, "x", "y", false))
	if want := cat(u16(uint16(len(disc(text)))), disc(text)); !bytes.Equal(got, want) {
		t.Fatalf("version 760:\n got %x\nwant %x", got, want)
	}
	e.board.SetState(world.GAMESTATE_SHUTDOWN)
	if got := dialSend(t, e, loginPacket(0x01, 860, "x", "y", false)); len(got) != 0 {
		t.Fatalf("SHUTDOWN replied %x", got)
	}
}

func TestLoginOpcodeState(t *testing.T) {
	store := newStore()
	e := newEnv(t, store, nil)
	for _, tc := range []struct {
		name    string
		opcode  byte
		state   world.GameState
		version uint16
		refusal string
	}{
		{"unknown_service", 0x02, world.GAMESTATE_NORMAL, 860, ""},
		{"startup", 0x01, world.GAMESTATE_STARTUP, 860, "Server is just starting up, please wait."},
		{"startup_version", 0x01, world.GAMESTATE_STARTUP, 859, "Only clients with protocol 8.6 allowed!"},
		{"maintenance", 0x01, world.GAMESTATE_MAINTAIN, 860, "Server is under maintenance, please re-connect in a while."},
		{"maintenance_version", 0x01, world.GAMESTATE_MAINTAIN, 861, "Only clients with protocol 8.6 allowed!"},
		{"shutdown_version", 0x01, world.GAMESTATE_SHUTDOWN, 859, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e.board.SetState(tc.state)
			pkt := loginPacket(tc.opcode, tc.version, "acc", "secret", true)
			if tc.refusal != "" {
				wantDisc(t, e, pkt, tc.refusal)
				return
			}
			if got := dialSend(t, e, pkt); len(got) != 0 {
				t.Fatalf("expected a silent close, got %x", got)
			}
		})
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	if len(store.lookups) != 0 {
		t.Fatalf("rejected login reached account lookup: %v", store.lookups)
	}
}

func TestHelpers(t *testing.T) {
	if v, ok := IPFromString("10.20.30.40"); !ok || v != ip4(10, 20, 30, 40) {
		t.Fatalf("IPFromString = %#x %v", v, ok)
	}
	if _, ok := IPFromString("::1"); ok {
		t.Fatal("IPv6 is not IPv4")
	}
}

func TestNoGoroutineLeak(t *testing.T) {
	st := newStore(sha1Acc(2, "acc", "secret", "Alice"))
	e := newEnv(t, st, nil)
	for i := 0; i < 3; i++ {
		decodeLogin(t, dialSend(t, e, loginPacket(0x01, 860, "acc", "secret", true)))
	}
	// Wait returns after the manager's tracked goroutines finish. A process-wide
	// count includes the runtime and does not prove this listener is idle.
	e.m.Stop()
	e.m.Wait()
	if n := e.m.Conns(); n != 0 {
		t.Fatalf("connections after stop: %d", n)
	}
}

func TestLoginReadsHolderEachLogin(t *testing.T) {
	st := newStore(sha1Acc(2, "acc", "secret", "Alice"))
	q := loginQueue(t)
	var resolved atomic.Int32
	e := newEnvWithDeps(t, st, nil, func(d *Deps) {
		d.Queue = q
		d.LoginMOTD = func() (int32, string) {
			if !q.OnQueue() {
				t.Error("MOTD resolved outside of the queue")
			}
			return 6 + resolved.Add(1), "MOTD: " + d.Config.Load().String(config.Motd)
		}
	}, str(config.Ip, "192.0.2.1"))
	login := func() []byte {
		return decodeLogin(t, dialSend(t, e, loginPacket(0x01, 860, "acc", "secret", true)))
	}
	if got, want := login(), cat([]byte{0x14}, lstr("7\nMOTD: Hello"), []byte{0x64, 1},
		lstr("Alice"), lstr("Forgotten"), u32(ip4(192, 0, 2, 1)), u16(7172), u16(30)); !bytes.Equal(got, want) {
		t.Fatalf("before the reload:\n got %x\nwant %x", got, want)
	}

	nc := e.cfg.Load()
	for _, set := range []cfgSet{str(config.Motd, "Reloaded"), flag(config.FreePremium, true), str(config.ServerName, "Novo"),
		num(config.GamePort, 7180), flag(config.OnOrOffCharlist, true), str(config.Ip, "198.51.100.1")} {
		nc = set(nc)
	}
	e.cfg.Store(nc)
	if got, want := login(), cat([]byte{0x14}, lstr("8\nMOTD: Reloaded"), []byte{0x64, 1},
		lstr("Alice"), lstr("Offline"), u32(ip4(198, 51, 100, 1)), u16(7180), u16(65535)); !bytes.Equal(got, want) {
		t.Fatalf("after the reload:\n got %x\nwant %x", got, want)
	}

	st.byName["vazia"] = persist.Account{Number: 3, Name: "vazia", Password: tools.Encrypt("secret", enums.ENCRYPTION_SHA1, false)}
	st.byID[3] = st.byName["vazia"]
	wantDisc(t, e, loginPacket(0x01, 860, "vazia", "secret", true),
		"This account does not contain any character yet.\nCreate a new character on the Novo website at http://example.org.")
	e.cfg.Store(func() *config.Config { n, _ := e.cfg.Load().WithString(config.Url, "http://novo.example"); return n }())
	wantDisc(t, e, loginPacket(0x01, 860, "vazia", "secret", true),
		"This account does not contain any character yet.\nCreate a new character on the Novo website at http://novo.example.")

	q.Shutdown()
	if got := dialSend(t, e, loginPacket(0x01, 860, "acc", "secret", true)); len(got) != 0 {
		t.Fatalf("stopped queue should close without 0x14: %x", got)
	}
	if got := resolved.Load(); got != 2 {
		t.Fatalf("expected one resolution by accepted list: %d", got)
	}
}

func TestLogin_CharacterListAndPremium(t *testing.T) {
	names := make([]string, math.MaxUint8+2)
	for i := range names {
		names[i] = fmt.Sprintf("Player %03d", i)
	}
	login := loginPacket(1, 860, "acc", "secret", true)
	wantNames := names[:math.MaxUint8]

	t.Run("account manager", func(t *testing.T) {
		account := sha1Acc(2, "acc", "secret", names...)
		account.PremiumDays = math.MaxUint16 + 1
		e := newEnv(t, newStore(account), []IPMask{{IP: loopbackIP}}, flag(config.AccountManager, true))
		want := append([]string{"Account Manager"}, wantNames[:math.MaxUint8-1]...)
		readL6LoginList(t, e, login, "0\nHello", want, math.MaxUint16)
	})
	t.Run("world catalog", func(t *testing.T) {
		store := newStore(sha1Acc(2, "acc", "secret", "Only Local"))
		servers := loadWorldServerFixture(t)
		e := newEnvWithDeps(t, store, nil, func(d *Deps) {
			d.Store = distributedLoginStore{store}
			d.WorldCatalog = &WorldCatalog{Servers: servers, LoadCharacters: func(uint32) []WorldCharacter {
				list := make([]WorldCharacter, len(names))
				for i, name := range names {
					list[i] = WorldCharacter{Name: name, WorldID: 0}
				}
				return list
			}}
		})
		readL6LoginList(t, e, login, "0\nHello", wantNames, 30)
	})
	t.Run("cast", func(t *testing.T) {
		q := loginQueue(t)
		casts := make([]world.CastInfo, len(names))
		for i, name := range names {
			casts[i] = world.CastInfo{Name: name, Viewers: 2}
		}
		account := persist.Account{Number: 1, PremiumDays: math.MaxUint32}
		e := newEnvWithDeps(t, newStore(account), []IPMask{{IP: loopbackIP}}, func(d *Deps) {
			d.Queue = q
			d.CastListForPassword = func(string) []world.CastInfo { return casts }
		}, flag(config.EnableCast, true))
		readL6LoginList(t, e, loginPacket(1, 860, "", "", true), "0\nHello", wantNames, math.MaxUint16)
	})
	t.Run("frame and MOTD limit", func(t *testing.T) {
		long := strings.Repeat("x", netmsg.MaxStringSize)
		account := sha1Acc(2, "acc", "secret", names...)
		e := newEnv(t, newStore(account), []IPMask{{IP: loopbackIP}}, str(config.Motd, long+long), str(config.ServerName, strings.Repeat("x", 1169)))
		// Leave room for six entries and the premium footer.
		readL6LoginList(t, e, login, "0\n"+long[:netmsg.MaxStringSize-2], names[:6], 30)
	})
}

func TestLogin_ClosesOnTruncatedCredentials(t *testing.T) {
	e := newEnv(t, newStore(), nil)
	packet := loginPacket(1, 860, strings.Repeat("x", netmsg.RSABlockSize), "", true)
	if got := dialSend(t, e, packet); len(got) != 0 {
		t.Fatalf("truncated login replied with %d bytes", len(got))
	}
}

const (
	loginHeaderBytes  = 2 + 2 + 12 // OS, version and the dat/spr/pic signatures ahead of the RSA block.
	rsaDecryptWarning = "[Warning - Protocol::RSA_decrypt]"
)

// loginFirstBlockOK reports whether the server can accept body as the checked part of a first packet:
// exactly one RSA block after the header whose plaintext starts with a zero byte.
func loginFirstBlockOK(body []byte) bool {
	if len(body) != loginHeaderBytes+netmsg.RSABlockSize {
		return false
	}
	block := bytes.Clone(body[loginHeaderBytes:])
	return netmsg.DefaultRSA().Decrypt(block) == nil && block[0] == 0
}

// loginOuterFrames splits data into [u16 length][payload] frames and fails on any inconsistency.
func loginOuterFrames(t *testing.T, data []byte) [][]byte {
	t.Helper()
	var frames [][]byte
	for len(data) > 0 {
		if len(data) < 2 || int(binary.LittleEndian.Uint16(data)) > len(data)-2 {
			t.Fatalf("inconsistent frame length in response %x", data)
		}
		n := int(binary.LittleEndian.Uint16(data))
		frames = append(frames, data[2:2+n])
		data = data[2+n:]
	}
	return frames
}

// FuzzLoginRawFirstPacket sends the whole first packet unstructured, so malformed RSA blocks,
// short headers and trailing bytes reach readLoginPacket.
func FuzzLoginRawFirstPacket(f *testing.F) {
	valid := loginPacketWithCredentials(1, 860, cat(lstr("acc"), lstr("secret")), true)
	// Strip the outer length, the Adler checksum and the service ID: the fuzzer rebuilds them.
	validBody := valid[2+4+1:]
	f.Add([]byte{})
	f.Add([]byte{0xff, 0xff})
	f.Add(make([]byte, loginHeaderBytes))
	f.Add(make([]byte, loginHeaderBytes+netmsg.RSABlockSize))
	f.Add(bytes.Repeat([]byte{0xFF}, loginHeaderBytes+netmsg.RSABlockSize))
	f.Add(validBody)
	f.Add(validBody[:len(validBody)-1])
	f.Add(append(bytes.Clone(validBody), 0, 1, 2))
	f.Fuzz(func(t *testing.T, body []byte) {
		if len(body) > 1024 {
			t.Skip()
		}
		e := newEnv(t, newStore(sha1Acc(2, "acc", "secret", "Alice")), nil)
		payload := append([]byte{0x01}, body...)
		frame := cat(u32(netmsg.AdlerChecksum(payload)), payload)
		got := dialSend(t, e, cat(u16(uint16(len(frame))), frame))

		if strings.Contains(e.logs.String(), " panicked: ") {
			t.Fatalf("login handler panicked: %s", e.logs.String())
		}
		if !loginFirstBlockOK(body) {
			if len(got) != 0 {
				t.Fatalf("a malformed RSA block got a response: %x", got)
			}
			if !strings.Contains(e.logs.String(), rsaDecryptWarning) && len(body) >= loginHeaderBytes {
				t.Fatalf("a rejected RSA block was not logged: %q", e.logs.String())
			}
			return
		}
		for _, payload := range loginOuterFrames(t, got) {
			if len(payload) < 4+8 || len(payload[4:])%8 != 0 {
				t.Fatalf("response payload of %d bytes is not a checksum plus XTEA blocks", len(payload))
			}
			if want := netmsg.AdlerChecksum(payload[4:]); binary.LittleEndian.Uint32(payload) != want {
				t.Fatalf("response checksum %x, want %x", payload[:4], want)
			}
		}
	})
}
