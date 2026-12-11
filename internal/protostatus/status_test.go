// SPDX-License-Identifier: GPL-3.0-or-later

package protostatus

import (
	"bytes"
	"encoding/binary"
	"encoding/xml"
	"fmt"
	"io"
	"math"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/db/dbtest"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/netmsg"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/server"
	"github.com/bitebait/otz/internal/server/servertest"
	"github.com/bitebait/otz/internal/world"
)

// The XML expectations come from a reference C program using the same libxml2 calls.

const (
	goldA = "<?xml version=\"1.0\"?>\n<tsqp version=\"1.0\"><serverinfo uptime=\"90\" ip=\"127.0.0.1\" servername=\"OTZ\" port=\"7171\" location=\"Brazil\" url=\"http://otland.net\" server=\"OTZ\" version=\"dev\" client=\"8.6\"/><owner name=\"Owner\" email=\"o@e.com\"/><players online=\"0\" max=\"100\" peak=\"0\"/><monsters total=\"0\"/><npcs total=\"0\"/><map name=\"forgotten\" author=\"Komic\" width=\"32768\" height=\"32768\"/><motd>Welcome to OTZ!</motd></tsqp>\n"
	goldB = "<?xml version=\"1.0\"?>\n<tsqp version=\"1.0\"><serverinfo uptime=\"3725\" ip=\"10.0.0.5\" servername=\"Tfs &amp; Co\" port=\"7171\" location=\"BR\" url=\"\" server=\"OTZ\" version=\"dev\" client=\"8.6\"/><owner name=\"Ana &lt;a&gt;\" email=\"a@b\"/><players online=\"2\" max=\"50\" peak=\"7\">Alice,4,20;Bob,0,8</players><monsters total=\"5\"/><npcs total=\"3\"/><map name=\"map\" author=\"me\" width=\"1024\" height=\"2048\"/><motd>Hello&#13;\nWorld</motd></tsqp>\n"
	goldC = "<?xml version=\"1.0\"?>\n<tsqp version=\"1.0\"><serverinfo uptime=\"1\" ip=\"\" servername=\"x\" port=\"7171\" location=\"\" url=\"\" server=\"OTZ\" version=\"dev\" client=\"8.6\"/><owner name=\"\" email=\"\"/><players online=\"0\" max=\"0\" peak=\"0\"/><monsters total=\"0\"/><npcs total=\"0\"/><map name=\"\" author=\"\" width=\"0\" height=\"0\"/><motd></motd></tsqp>\n"
)

type cfgSet func(c *config.Config) *config.Config

func str(k config.StringKey, v string) cfgSet {
	return func(c *config.Config) *config.Config { n, _ := c.WithString(k, v); return n }
}
func num(k config.NumberKey, v int32) cfgSet {
	return func(c *config.Config) *config.Config { n, _ := c.WithNumber(k, v); return n }
}

func mkConfig(sets ...cfgSet) *config.Holder {
	c := &config.Config{}
	for _, s := range sets {
		c = s(c)
	}
	return config.NewHolder(c)
}

// Guard the fake clock because the server reads it on another goroutine.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }

func (c *clock) advance(d time.Duration) { c.mu.Lock(); c.t = c.t.Add(d); c.mu.Unlock() }

var epoch = time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

func newStatus(up time.Duration) (*world.StatusBoard, *clock) {
	return world.NewStatusBoard(epoch), &clock{t: epoch.Add(up)}
}

func TestStatusStringGolden(t *testing.T) {
	b, ck := newStatus(90 * time.Second)
	b.SetMapDimensions(32768, 32768)
	cfg := mkConfig(str(config.Ip, "127.0.0.1"), str(config.ServerName, "OTZ"), num(config.LoginPort, 7171),
		str(config.Location, "Brazil"), str(config.Url, "http://otland.net"), str(config.OwnerName, "Owner"),
		str(config.OwnerEmail, "o@e.com"), num(config.MaxPlayers, 100), str(config.MapName, "forgotten"),
		str(config.MapAuthor, "Komic"), str(config.Motd, "Welcome to OTZ!"))
	s := New(Deps{Config: cfg, Status: b, Now: ck.now})
	if got := s.StatusString(false); got != goldA {
		t.Fatalf("A:\n%q\n%q", got, goldA)
	}
	// xmlNodeSetContent with an empty string leaves the player list without a child.
	if got := s.StatusString(true); got != goldA {
		t.Fatalf("A with empty list:\n%q", got)
	}

	b, ck = newStatus(3725 * time.Second)
	b.SetPlayersOnline(2)
	b.SetPlayersRecord(7)
	b.SetMonstersOnline(5)
	b.SetNpcsOnline(3)
	b.SetMapDimensions(1024, 2048)
	b.SetPlayers([]world.PlayerInfo{{Name: "Alice", Level: 20, Vocation: 4}, {Name: "Bob", Level: 8}})
	cfg = mkConfig(str(config.Ip, "10.0.0.5"), str(config.ServerName, "Tfs & Co"), num(config.LoginPort, 7171),
		str(config.Location, "BR"), str(config.OwnerName, "Ana <a>"), str(config.OwnerEmail, "a@b"),
		num(config.MaxPlayers, 50), str(config.MapName, "map"), str(config.MapAuthor, "me"),
		str(config.Motd, "Hello\r\nWorld"))
	s = New(Deps{Config: cfg, Status: b, Now: ck.now})
	if got := s.StatusString(true); got != goldB {
		t.Fatalf("B:\n%q\n%q", got, goldB)
	}

	// An empty MOTD still includes a text node.
	b, ck = newStatus(time.Second)
	s = New(Deps{Config: mkConfig(str(config.ServerName, "x"), num(config.LoginPort, 7171)), Status: b, Now: ck.now})
	if got := s.StatusString(true); got != goldC {
		t.Fatalf("C:\n%q\n%q", got, goldC)
	}
}

func TestXMLEscapeGolden(t *testing.T) {
	doc := func(sendPlayers bool, content, name, motd string) string {
		root := (&xmlElem{name: "tsqp"}).attr("version", "1.0")
		root.children = append(root.children,
			(&xmlElem{name: "serverinfo"}).attr("uptime", "42").attr("servername", name))
		pl := (&xmlElem{name: "players"}).attr("online", "1")
		if sendPlayers && content != "" {
			pl.text, pl.hasText = content, true
		}
		root.children = append(root.children, pl,
			(&xmlElem{name: "monsters"}).attr("total", "0"),
			&xmlElem{name: "motd", text: motd, hasText: true})
		return xmlDocString(root)
	}
	h := "<?xml version=\"1.0\"?>\n<tsqp version=\"1.0\"><serverinfo uptime=\"42\" servername=\""
	cases := []struct{ got, want string }{
		{doc(false, "", "Plain", "Welcome"), h + "Plain\"/><players online=\"1\"/><monsters total=\"0\"/><motd>Welcome</motd></tsqp>\n"},
		{doc(true, "", "Plain", ""), h + "Plain\"/><players online=\"1\"/><monsters total=\"0\"/><motd></motd></tsqp>\n"},
		{doc(true, "A,1,10;B,2,20", "Plain", "x"), h + "Plain\"/><players online=\"1\">A,1,10;B,2,20</players><monsters total=\"0\"/><motd>x</motd></tsqp>\n"},
		{doc(false, "", "a&b<c>d\"e'f\n\r\tg", "t&<>\"'\r\nz"),
			h + "a&amp;b&lt;c&gt;d&quot;e'f&#10;&#13;&#9;g\"/><players online=\"1\"/><monsters total=\"0\"/><motd>t&amp;&lt;&gt;\"'&#13;\nz</motd></tsqp>\n"},
		{doc(false, "", "caf\xc3\xa9 \xe2\x82\xac", "caf\xc3\xa9 \xe2\x82\xac"),
			h + "caf&#xE9; &#x20AC;\"/><players online=\"1\"/><monsters total=\"0\"/><motd>caf&#xE9; &#x20AC;</motd></tsqp>\n"},
		{doc(false, "", "caf\xe9", "caf\xe9"),
			h + "caf&#xFFFD;\"/><players online=\"1\"/><monsters total=\"0\"/><motd>caf&#xFFFD;</motd></tsqp>\n"},
	}
	for i, c := range cases {
		if c.got != c.want {
			t.Errorf("case %d:\n got %q\nwant %q", i, c.got, c.want)
		}
	}
}

// statusEP is the in-process address of one status listener. query dials ep.net,
// the same network that accepted the listener.
type statusEP struct {
	net  *servertest.Network
	addr string
}

func startServer(t *testing.T, s *Server) statusEP {
	t.Helper()
	m, ep := startStatusListener(t, s)
	t.Cleanup(func() { m.Stop(); m.Wait() })
	return ep
}

func startStatusListener(t *testing.T, s *Server) (*server.Manager, statusEP) {
	t.Helper()
	netw := servertest.New()
	m := server.NewManager(server.Options{
		PoisonRecv: true,
		Listen: func(netip.AddrPort) (net.Listener, error) {
			return netw.Listen(netip.MustParseAddr("127.0.0.1"))
		},
	})
	if err := m.Add(s.Service(), 7171, []netip.Addr{netip.MustParseAddr("127.0.0.1")}); err != nil {
		t.Fatal(err)
	}
	return m, statusEP{net: netw, addr: m.Addrs()[0].String()}
}

func query(t *testing.T, ep statusEP, body []byte) []byte {
	t.Helper()
	c, err := ep.net.Dial(ep.addr, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(3 * time.Second))
	if _, err := c.Write(append([]byte{byte(len(body)), byte(len(body) >> 8)}, body...)); err != nil {
		t.Fatal(err)
	}
	out, err := io.ReadAll(c)
	if err != nil {
		t.Fatalf("reading the reply: %v", err)
	}
	return out
}

func testServer(t *testing.T, timeout int32) (*Server, *world.StatusBoard, *clock) {
	t.Helper()
	b, ck := newStatus(90 * time.Second)
	b.SetMapDimensions(32768, 32768)
	b.SetPlayersOnline(2)
	b.SetPlayersRecord(9)
	b.SetPlayers([]world.PlayerInfo{{Name: "Alice", Level: 20, Vocation: 4}, {Name: "Alfred", Level: 8, Vocation: 8}, {Name: "Bob", Level: 15, Vocation: 1}})
	cfg := mkConfig(str(config.Ip, "127.0.0.1"), str(config.ServerName, "Forgotten"), num(config.LoginPort, 7171),
		str(config.Location, "Brazil"), str(config.Url, "http://otland.net"), str(config.OwnerName, "Owner"),
		str(config.OwnerEmail, "o@e.com"), num(config.MaxPlayers, 100), str(config.MapName, "forgotten"),
		str(config.MapAuthor, "Komic"), str(config.Motd, "Welcome"), num(config.StatusqueryTimeout, timeout))
	return New(Deps{Config: cfg, Status: b, Now: ck.now}), b, ck
}

func TestStatusPersistedRecordOnWire(t *testing.T) {
	d := dbtest.NewPureSchema(t)
	if _, err := d.Exec("INSERT INTO server_record (record, world_id, timestamp) VALUES (-1, 0, 200), (12, 0, 100), (99, 5, 300)"); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name    string
		worldID int32
		peak    string
		wire    [4]byte
	}{
		{"latestInWorld", 0, "-1", [4]byte{0xff, 0xff, 0xff, 0xff}},
		{"otherWorld", 5, "99", [4]byte{99, 0, 0, 0}},
		{"noRow", 6, "0", [4]byte{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, b, _, _ := freshServer(t, 0)
			g := world.NewGame(nil, nil)
			g.SetPersistence(persist.New(d, persist.Config{WorldID: tc.worldID}))
			g.Status = b
			g.LoadGameState()
			addr := startServer(t, s)
			xml := query(t, addr, []byte("\xff\xffinfo"))
			if want := `<players online="0" max="100" peak="` + tc.peak + `"/>`; !strings.Contains(string(xml), want) {
				t.Errorf("XML without %s: %s", want, xml)
			}
			want := append([]byte{13, 0, 0x20, 0, 0, 0, 0, 100, 0, 0, 0}, tc.wire[:]...)
			if got := query(t, addr, []byte{0xff, 0x01, 0x08, 0}); !bytes.Equal(got, want) {
				t.Errorf("0x20 = % x, expected % x", got, want)
			}
		})
	}
}

func TestInfoRawXML(t *testing.T) {
	s, _, _ := testServer(t, 0)
	addr := startServer(t, s)
	got := query(t, addr, []byte("\xff\xffinfo"))
	if string(got) != s.StatusString(false) || !strings.HasPrefix(string(got), "<?xml version=\"1.0\"?>\n<tsqp") {
		t.Fatalf("info:\n%q", got)
	}
	got = query(t, addr, []byte("\xff\xffinfo\x01"))
	if string(got) != s.StatusString(true) || !strings.Contains(string(got), ">Alice,4,20;Alfred,8,8;Bob,1,15</players>") {
		t.Fatalf("info + players:\n%q", got)
	}
	if got = query(t, addr, []byte("\xff\xffinfo\x00")); string(got) != s.StatusString(false) {
		t.Fatalf("info + 0x00:\n%q", got)
	}
	if got = query(t, addr, []byte("\xff\xffinfx")); len(got) != 0 {
		t.Fatalf("invalid request replied %q", got)
	}
	if got = query(t, addr, []byte("\xff\x77")); len(got) != 0 {
		t.Fatalf("unknown type replied %q", got)
	}
}

func lstr(s string) []byte {
	return append([]byte{byte(len(s)), byte(len(s) >> 8)}, s...)
}

func u32(v uint32) []byte {
	var b [4]byte
	binary.LittleEndian.PutUint32(b[:], v)
	return b[:]
}

func cat(parts ...[]byte) []byte { return bytes.Join(parts, nil) }

func TestStatusXMLAndSoftwareBlockShareIdentity(t *testing.T) {
	previous := enums.SoftwareVersion
	t.Cleanup(func() { enums.SoftwareVersion = previous })
	for _, tc := range []struct {
		version, want string
	}{
		{"dev", "dev"},
		{"0.1.0", "0.1.0"},
		{"v0.1.0", "0.1.0"},
	} {
		t.Run(tc.version, func(t *testing.T) {
			enums.SoftwareVersion = tc.version
			s, _, _ := testServer(t, 0)
			xml := s.StatusString(false)
			wantXML := `server="OTZ" version="` + tc.want + `" client="8.6"`
			if !strings.Contains(xml, wantXML) {
				t.Errorf("xml status missing %q\n%s", wantXML, xml)
			}
			out := netmsg.GetOutputMessage()
			t.Cleanup(out.Release)
			s.GetInfo(RequestServerSoftwareInfo, out, nil)
			want := cat([]byte{0x23}, lstr("OTZ"), lstr(tc.want), lstr("8.6"))
			if !bytes.Equal(out.OutputBuffer(), want) {
				t.Errorf("software block:\n got %x\nwant %x", out.OutputBuffer(), want)
			}
		})
	}
}

func TestInfoBinaryAllBlocks(t *testing.T) {
	s, _, _ := testServer(t, 0)
	addr := startServer(t, s)
	name := lstr("Al~")
	req := cat([]byte{0xFF, 0x01, 0xFF, 0x00}, name)

	want := cat(
		[]byte{0x10}, lstr("Forgotten"), lstr("127.0.0.1"), lstr("7171"),
		[]byte{0x11}, lstr("Owner"), lstr("o@e.com"),
		[]byte{0x12}, lstr("Welcome"), lstr("Brazil"), lstr("http://otland.net"), u32(0), u32(90),
		[]byte{0x20}, u32(2), u32(100), u32(9),
		[]byte{0x30}, lstr("forgotten"), lstr("Komic"), []byte{0x00, 0x80, 0x00, 0x80},
		[]byte{0x21}, u32(3), lstr("Alice"), u32(20), lstr("Alfred"), u32(8), lstr("Bob"), u32(15),
		[]byte{0x22, 0x00},
		[]byte{0x23}, lstr(enums.SoftwareName), lstr(enums.Version()), lstr(enums.SoftwareProtocol),
	)
	frame := cat([]byte{byte(len(want)), byte(len(want) >> 8)}, want)

	if got := query(t, addr, req); !bytes.Equal(got, frame) {
		t.Fatalf("all blocks:\n got %x\nwant %x", got, frame)
	}

	for name, wantByte := range map[string]byte{"bob": 1, "BOB": 1, "Bo~": 1, "Bo*": 1, "Al~": 0, "Zed": 0, "Zed~": 0, "~": 0, "": 0} {
		got := query(t, addr, cat([]byte{0xFF, 0x01, 0x40, 0x00}, lstr(name)))
		if want := []byte{0x02, 0x00, 0x22, wantByte}; !bytes.Equal(got, want) {
			t.Errorf("0x22 %q: %x, expected %x", name, got, want)
		}
	}

	// Binary response blocks follow r3777 order, regardless of bit order.
	got := query(t, addr, []byte{0xFF, 0x01, 0x88, 0x00})
	var w2 = cat([]byte{0x20}, u32(2), u32(100), u32(9), []byte{0x23}, lstr(enums.SoftwareName), lstr(enums.Version()), lstr(enums.SoftwareProtocol))
	if want := cat([]byte{byte(len(w2)), 0}, w2); !bytes.Equal(got, want) {
		t.Fatalf("0x88:\n got %x\nwant %x", got, want)
	}
	// A zero mask still produces an empty frame with a length prefix.
	got = query(t, addr, []byte{0xFF, 0x01, 0x00, 0x00})
	if want := []byte{0x00, 0x00}; !bytes.Equal(got, want) {
		t.Fatalf("with no bits: %x", got)
	}
}

func TestStatusTimeoutPerIP(t *testing.T) {
	s, _, ck := testServer(t, 5000)
	addr := startServer(t, s)
	req := []byte("\xff\xffinfo")
	if got := query(t, addr, req); len(got) == 0 {
		t.Fatal("the 1st query should respond")
	}
	ck.advance(4999 * time.Millisecond)
	if got := query(t, addr, req); len(got) != 0 {
		t.Fatal("inside of statusTimeout the query should be closed without a reply")
	}
	// A rejected query does not extend the timeout.
	ck.advance(2 * time.Millisecond)
	if got := query(t, addr, req); len(got) == 0 {
		t.Fatal("past statusTimeout the query should respond")
	}
}

func TestStatusHistorySurvivesTimeoutReload(t *testing.T) {
	s, _, ck := testServer(t, 1000)
	const originalIP, otherIP = 1, 2
	if !s.allow(originalIP) {
		t.Fatal("first query refused")
	}
	ck.advance(61 * time.Minute)
	if !s.allow(otherIP) {
		t.Fatal("New IP refused")
	}
	updated, err := s.d.Config.Load().WithNumber(config.StatusqueryTimeout, int32((2 * time.Hour).Milliseconds()))
	if err != nil {
		t.Fatal(err)
	}
	s.d.Config.Store(updated)
	if s.allow(originalIP) {
		t.Error("history of 61 minutes vanished before the increase of statusTimeout")
	}
	ck.advance(59 * time.Minute)
	if !s.allow(originalIP) {
		t.Error("statusTimeout should expire on the exact millisecond, without renewing on refusal")
	}
}

func TestPurgeExpiredEntries(t *testing.T) {
	s, _, ck := testServer(t, 1000)
	for ip := uint32(1); ip <= 50; ip++ {
		s.allow(ip)
	}
	if len(s.last) != 50 {
		t.Fatalf("entries = %d", len(s.last))
	}
	ck.advance(maxStatusAge * time.Millisecond)
	if !s.allow(99) {
		t.Fatal("New IP blocked")
	}
	if len(s.last) != 1 {
		t.Fatalf("expired entries were not discarded: %d", len(s.last))
	}
	ck.advance(purgeEvery*time.Millisecond - 500*time.Millisecond)
	s.allow(7)
	ck.advance(500 * time.Millisecond)
	s.allow(8)
	if s.allow(7) {
		t.Fatal("IP 7 still inside of the deadline should be refused")
	}
}

func TestStatusHistoryCapacity(t *testing.T) {
	s, _, _ := testServer(t, 1000)
	for ip := uint32(1); ip <= maxStatusIPs+1; ip++ {
		if !s.allow(ip) {
			t.Fatalf("New IP %d refused", ip)
		}
	}
	if len(s.last) != maxStatusIPs || s.allow(maxStatusIPs+1) {
		t.Fatalf("expected %d entries and the active limit on the last IP", maxStatusIPs)
	}
}

func TestPlayerByNameWildcard(t *testing.T) {
	ps := []world.PlayerInfo{{Name: "Alice"}, {Name: "Alfred"}, {Name: "Bob"}}
	cases := map[string]bool{
		"alice": true, "ALICE": true, "Ali": false, "Ali~": true, "ali*": true, "Al~": false, "A~": false,
		"B~": true, "Bo": false, "Zed~": false, "": false, "~": false, "*": false,
	}
	for name, want := range cases {
		if got, _ := playerByNameWildcard(ps, name, 0); got != want {
			t.Errorf("%q = %v, expected %v", name, got, want)
		}
	}
	if got, _ := playerByNameWildcard([]world.PlayerInfo{{Name: "Only"}}, "~", 0); !got {
		t.Error(`"~" with only one player should match`)
	}
}

// Ghosts count toward wildcard ambiguity.
func TestStatusGhosts(t *testing.T) {
	s, b, _ := testServer(t, 0)
	b.SetPlayersOnline(3)
	b.SetPlayers([]world.PlayerInfo{
		{Name: "Alice", Level: 20, Vocation: 4},
		{Name: "Alfred", Level: 8, Ghost: true},
		{Name: "Bob", Level: 15, Ghost: true},
	})
	addr := startServer(t, s)
	for name, wantByte := range map[string]byte{
		"Al~": 0, "AL*": 0, "Ali~": 1, "alice": 1, "Alf~": 0, "Alfred": 0, "Bob": 0, "B*": 0,
	} {
		got := query(t, addr, cat([]byte{0xFF, 0x01, 0x40, 0x00}, lstr(name)))
		if want := []byte{0x02, 0x00, 0x22, wantByte}; !bytes.Equal(got, want) {
			t.Errorf("0x22 %q: %x, expected %x", name, got, want)
		}
	}

	want := cat([]byte{0x21}, u32(1), lstr("Alice"), u32(20))
	if got := query(t, addr, []byte{0xFF, 0x01, 0x20, 0x00}); !bytes.Equal(got, cat([]byte{byte(len(want)), 0}, want)) {
		t.Errorf("0x21: %x, expected only Alice", got)
	}
	xml := string(query(t, addr, []byte("\xff\xffinfo\x01")))
	if !strings.Contains(xml, `<players online="3" max="100" peak="9">Alice,4,20</players>`) {
		t.Errorf("XML: total expected 3 and only Alice in the list: %s", xml)
	}
	b.SetPlayers([]world.PlayerInfo{{Name: "Alice"}, {Name: "Bob", Ghost: true}})
	if got := query(t, addr, cat([]byte{0xFF, 0x01, 0x40, 0x00}, lstr("Al~"))); !bytes.Equal(got, []byte{2, 0, 0x22, 1}) {
		t.Errorf("0x22 without a second prefix match: %x", got)
	}
}

func TestStatusOpcodesAndGhostWildcard(t *testing.T) {
	s, b, ck := testServer(t, 0)
	addr := startServer(t, s)
	for _, body := range [][]byte{
		{0xFF, 0x00, 'i', 'n', 'f', 'o'},
		{0xFF, 0xFF, 'I', 'N', 'F', 'O'},
		{0xFF, 0xFF, 'i', 'n', 'f'},
	} {
		if got := query(t, addr, body); len(got) != 0 {
			t.Errorf("request %x: expected a silent close, got %x", body, got)
		}
	}

	b.SetPlayers([]world.PlayerInfo{
		{Name: "Knight", Level: 20},
		{Name: "GM Knight", Level: 100, GhostUntil: world.StatusMillis(ck.now())},
	})
	request := cat([]byte{0xFF, 0x01, 0x60, 0x00}, lstr("gm k*"))
	want := cat([]byte{0x21}, u32(1), lstr("Knight"), u32(20), []byte{0x22, 0x00})
	if got := query(t, addr, request); !bytes.Equal(got, cat([]byte{byte(len(want)), 0}, want)) {
		t.Errorf("hidden GM: got %x, want payload %x", got, want)
	}
	ck.advance(time.Millisecond)
	want = cat([]byte{0x21}, u32(2), lstr("Knight"), u32(20), lstr("GM Knight"), u32(100), []byte{0x22, 0x01})
	if got := query(t, addr, request); !bytes.Equal(got, cat([]byte{byte(len(want)), 0}, want)) {
		t.Errorf("visible GM: got %x, want payload %x", got, want)
	}
}

func TestNoGoroutineLeak(t *testing.T) {
	s, _, _ := testServer(t, 0)
	m, ep := startStatusListener(t, s)
	for i := 0; i < 3; i++ {
		query(t, ep, []byte("\xff\xffinfo"))
	}
	// Wait returns after the manager's tracked goroutines finish. A process-wide
	// count includes the runtime and does not prove this listener is idle.
	m.Stop()
	m.Wait()
	if n := m.Conns(); n != 0 {
		t.Fatalf("connections after stop: %d", n)
	}
}

func freshServer(t *testing.T, timeout int32) (*Server, *world.StatusBoard, *clock, *config.Holder) {
	t.Helper()
	b := world.NewStatusBoard()
	ck := &clock{t: epoch}
	b.SetMapDimensions(32768, 32768)
	h := mkConfig(str(config.Ip, "127.0.0.1"), str(config.ServerName, "Forgotten"), num(config.LoginPort, 7171),
		num(config.MaxPlayers, 100), num(config.StatusqueryTimeout, timeout))
	return New(Deps{Config: h, Status: b, Now: ck.now}), b, ck, h
}

func uptimeAttr(t *testing.T, xml string) string {
	t.Helper()
	const k = `<serverinfo uptime="`
	i := strings.Index(xml, k)
	if i < 0 {
		t.Fatalf("without serverinfo: %q", xml)
	}
	rest := xml[i+len(k):]
	return rest[:strings.IndexByte(rest, '"')]
}

func TestUptimeFirstInfoAndBinary(t *testing.T) {
	s, b, ck, _ := freshServer(t, 0)
	addr := startServer(t, s)
	if b.Uptime(ck.now().Add(time.Hour)) != 0 {
		t.Fatal("before the 1st request the uptime should be 0")
	}
	ck.advance(10 * time.Second)
	if got := uptimeAttr(t, string(query(t, addr, []byte("\xff\xffinfo")))); got != "0" {
		t.Fatalf("1st info: uptime=%s, expected 0", got)
	}
	if want := epoch.Add(10 * time.Second); !b.Start().Equal(want) {
		t.Fatalf("start = %v, expected %v", b.Start(), want)
	}
	ck.advance(5999 * time.Millisecond)
	got := query(t, addr, []byte{0xFF, 0x01, 0x04, 0x00})
	body := cat([]byte{0x12}, lstr(""), lstr(""), lstr(""), u32(0), u32(5))
	if want := cat([]byte{byte(len(body)), 0}, body); !bytes.Equal(got, want) {
		t.Fatalf("0x12 at +5999 ms:\n got %x\nwant %x", got, want)
	}
	ck.advance(time.Millisecond)
	if got := uptimeAttr(t, string(query(t, addr, []byte("\xff\xffinfo")))); got != "6" {
		t.Fatalf("XML at +6 s: uptime=%s", got)
	}
}

func TestUptimeUnixMilliseconds(t *testing.T) {
	for _, tc := range []struct {
		name      string
		startMS   int64
		remainder time.Duration
	}{
		{name: "Unix epoch"},
		{name: "half a millisecond before the Unix epoch", remainder: -500 * time.Microsecond},
		{name: "outside the nanosecond range", startMS: 1 << 45, remainder: 999 * time.Microsecond},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, ck, _ := freshServer(t, 0)
			ck.t = time.UnixMilli(tc.startMS).Add(tc.remainder)
			addr := startServer(t, s)
			info := []byte("\xff\xffinfo")
			if got := uptimeAttr(t, string(query(t, addr, info))); got != "0" {
				t.Fatalf("uptime on the first request = %s, expected 0", got)
			}
			// Truncate each time to milliseconds before subtracting.
			ck.advance(999*time.Millisecond - tc.remainder)
			if got := uptimeAttr(t, string(query(t, addr, info))); got != "0" {
				t.Fatalf("uptime in +999 ms = %s, expected 0", got)
			}
			ck.advance(time.Millisecond)
			got := query(t, addr, []byte{0xFF, 0x01, 0x04, 0x00})
			body := cat([]byte{0x12}, lstr(""), lstr(""), lstr(""), u32(0), u32(1))
			if want := cat([]byte{byte(len(body)), 0}, body); !bytes.Equal(got, want) {
				t.Fatalf("0x12 at +1000 ms:\n got %x\nwant %x", got, want)
			}
		})
	}
}

func TestStatusTimeoutBeforeUnixEpoch(t *testing.T) {
	s, _, ck, _ := freshServer(t, 1000)
	ck.t = time.Unix(0, -500_000)
	addr := startServer(t, s)
	info := []byte("\xff\xffinfo")
	if got := uptimeAttr(t, string(query(t, addr, info))); got != "0" {
		t.Fatalf("uptime on the first request = %s, expected 0", got)
	}
	ck.advance(999*time.Millisecond + 500*time.Microsecond)
	if got := query(t, addr, info); len(got) != 0 {
		t.Fatalf("query in +999 ms replied %q before the end of the limit", got)
	}
	ck.advance(time.Millisecond)
	if got := uptimeAttr(t, string(query(t, addr, info))); got != "1" {
		t.Fatalf("uptime in +1000 ms = %s, expected 1", got)
	}
}

// The first accepted status query starts the uptime clock.
func TestUptimeStartOnlyWhenTouched(t *testing.T) {
	s, b, ck, _ := freshServer(t, 5000)
	addr := startServer(t, s)
	query(t, addr, []byte("\xff\x77"))
	ck.advance(time.Second)
	if got := query(t, addr, []byte("\xff\xffinfo")); len(got) != 0 {
		t.Fatalf("request inside of the limit replied %q", got)
	}
	ck.advance(time.Hour)
	if b.Uptime(ck.now()) != 0 || !b.Start().Equal(time.Unix(0, 0)) {
		t.Fatalf("refused request wrote the start: %v", b.Start())
	}
	ck.advance(6 * time.Second)
	query(t, addr, []byte("\xff\xffinfx"))
	if b.Uptime(ck.now().Add(time.Hour)) != 0 {
		t.Fatal(`"infx" wrote the start`)
	}
	ck.advance(6 * time.Second)
	if got := query(t, addr, []byte{0xFF, 0x01, 0x00, 0x00}); !bytes.Equal(got, []byte{0, 0}) {
		t.Fatalf("0x01 with no bits: %x", got)
	}
	start := ck.now()
	if !b.Start().Equal(start) {
		t.Fatalf("start = %v, expected %v (the of the accepted 0x01)", b.Start(), start)
	}
	ck.advance(6 * time.Second)
	query(t, addr, []byte("\xff\xffinfo"))
	if !b.Start().Equal(start) {
		t.Fatalf("2nd request changed the start: %v", b.Start())
	}
}

// Concurrent Touch calls share the first observed start time.
func TestUptimeConcurrentTouch(t *testing.T) {
	s, b, ck, _ := freshServer(t, 0)
	addr := startServer(t, s)
	const n = 16
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(2)
		go func(i int) {
			defer wg.Done()
			<-start
			b.Touch(epoch.Add(time.Duration(i+1) * time.Second))
			_ = b.Uptime(epoch.Add(time.Hour))
		}(i)
		go func() {
			defer wg.Done()
			<-start
			query(t, addr, []byte("\xff\xffinfo"))
		}()
	}
	close(start)
	wg.Wait()
	first := b.Start()
	if first.Before(epoch) || first.After(epoch.Add(n*time.Second)) {
		t.Fatalf("start outside expected of the: %v", first)
	}
	b.Touch(epoch.Add(24 * time.Hour))
	ck.advance(48 * time.Hour)
	if !b.Start().Equal(first) {
		t.Fatalf("Later Touch changed the start: %v → %v", first, b.Start())
	}
}

func TestConfigFromHolderEachUse(t *testing.T) {
	s, _, ck, h := freshServer(t, 5000)
	addr := startServer(t, s)
	if got := string(query(t, addr, []byte("\xff\xffinfo"))); !strings.Contains(got, `servername="Forgotten"`) {
		t.Fatalf("before the reload: %q", got)
	}
	nc, _ := h.Load().WithString(config.ServerName, "Reloaded")
	nc, _ = nc.WithNumber(config.StatusqueryTimeout, 0)
	h.Store(nc)
	ck.advance(time.Millisecond)
	got := string(query(t, addr, []byte("\xff\xffinfo")))
	if !strings.Contains(got, `servername="Reloaded"`) {
		t.Fatalf("after the reload: %q", got)
	}
}

func TestStatusTimedGhostIsDecidedAtResponseTime(t *testing.T) {
	for _, tc := range []struct {
		name       string
		until      int64 // Milliseconds from the response time to the ghost deadline.
		ghost      bool
		hidden     bool
		noDeadline bool
	}{
		{name: "expired 1 ms earlier, shown", until: -1},
		{name: "at the end millisecond, stays hidden", hidden: true},
		{name: "1 ms before the end, hidden", until: +1, hidden: true},
		{name: "no deadline, shown", noDeadline: true},
		{name: "Ghost flag stays hidden after the deadline", until: -1000, ghost: true, hidden: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, b, ck := testServer(t, 0)
			now := world.StatusMillis(ck.now())
			until := now + tc.until
			if tc.noDeadline {
				until = 0
			}
			b.SetPlayersOnline(2)
			b.SetPlayers([]world.PlayerInfo{
				{Name: "Alice", Level: 20, Vocation: 4},
				{Name: "Alfred", Level: 8, Vocation: 8, Ghost: tc.ghost, GhostUntil: until},
			})
			addr := startServer(t, s)

			xml := string(query(t, addr, []byte("\xff\xffinfo\x01")))
			list := "Alice,4,20"
			if !tc.hidden {
				list += ";Alfred,8,8"
			}
			if !strings.Contains(xml, `<players online="2" max="100" peak="9">`+list+`</players>`) {
				t.Errorf("XML: expected the list %q: %s", list, xml)
			}

			want := cat([]byte{0x21}, u32(1), lstr("Alice"), u32(20))
			if !tc.hidden {
				want = cat([]byte{0x21}, u32(2), lstr("Alice"), u32(20), lstr("Alfred"), u32(8))
			}
			if got := query(t, addr, []byte{0xFF, 0x01, 0x20, 0x00}); !bytes.Equal(got, cat([]byte{byte(len(want)), 0}, want)) {
				t.Errorf("0x21: %x, expected %x", got, want)
			}

			wantByte := byte(1)
			if tc.hidden {
				wantByte = 0
			}
			for name, w := range map[string]byte{"Alfred": wantByte, "Alf~": wantByte, "alfred": wantByte, "Al~": 0, "Alice": 1} {
				got := query(t, addr, cat([]byte{0xFF, 0x01, 0x40, 0x00}, lstr(name)))
				if want := []byte{0x02, 0x00, 0x22, w}; !bytes.Equal(got, want) {
					t.Errorf("0x22 %q: %x, expected %x", name, got, want)
				}
			}
		})
	}
}

// A snapshot changes visibility as its ghost deadline passes.
func TestStatusTimedGhostExpiresWithoutRepublishing(t *testing.T) {
	s, b, ck := testServer(t, 0)
	now := world.StatusMillis(ck.now())
	b.SetPlayersOnline(2)
	b.SetPlayers([]world.PlayerInfo{{Name: "Alice", Level: 20, Vocation: 4}, {Name: "Alfred", Level: 8, Vocation: 8, GhostUntil: now + 10}})
	addr := startServer(t, s)
	hidden := cat([]byte{0x21}, u32(1), lstr("Alice"), u32(20))
	shown := cat([]byte{0x21}, u32(2), lstr("Alice"), u32(20), lstr("Alfred"), u32(8))
	frame := func(p []byte) []byte { return cat([]byte{byte(len(p)), 0}, p) }
	if got := query(t, addr, []byte{0xFF, 0x01, 0x20, 0x00}); !bytes.Equal(got, frame(hidden)) {
		t.Fatalf("before the end: %x", got)
	}
	ck.advance(10 * time.Millisecond) // A ghost is still hidden exactly at the deadline.
	if got := query(t, addr, []byte{0xFF, 0x01, 0x20, 0x00}); !bytes.Equal(got, frame(hidden)) {
		t.Fatalf("at the deadline: %x", got)
	}
	ck.advance(time.Millisecond)
	if got := query(t, addr, []byte{0xFF, 0x01, 0x20, 0x00}); !bytes.Equal(got, frame(shown)) {
		t.Fatalf("1 ms after the end: %x, expected the Alfred in the list", got)
	}
}

// Advance one millisecond per clock read to catch inconsistent snapshots.
type tickClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *tickClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	v := c.t
	c.t = c.t.Add(time.Millisecond)
	return v
}

// Read one timestamp so the count and list agree.
func TestStatusGhostClockIsReadOncePerResponse(t *testing.T) {
	b := world.NewStatusBoard(epoch)
	tick := &tickClock{t: epoch.Add(time.Minute)}
	first := world.StatusMillis(tick.t)
	b.SetPlayersOnline(1)
	b.SetPlayers([]world.PlayerInfo{{Name: "Alfred", Level: 8, Vocation: 8, GhostUntil: first}})
	s := New(Deps{Config: mkConfig(num(config.MaxPlayers, 100)), Status: b, Now: tick.now})
	out := netmsg.GetOutputMessage()
	s.GetInfo(RequestExtPlayersInfo, out, nil)
	got := out.Finish(netmsg.SendFlags{})
	want := cat([]byte{0x21}, u32(0))
	if !bytes.Equal(got, cat([]byte{byte(len(want)), 0}, want)) {
		t.Errorf("0x21 with the read hour once: %x, expected the count 0 and no player (%x)", got, want)
	}
}

func TestStatus_CountsXMLAndBinaryWidths(t *testing.T) {
	for _, tc := range []struct {
		count uint32
		text  string
	}{
		{math.MaxInt32, "2147483647"},
		{1 << 31, "-2147483648"},
		{math.MaxUint32, "-1"},
	} {
		t.Run(tc.text, func(t *testing.T) {
			b, ck := newStatus(0)
			b.SetPlayersOnline(tc.count)
			b.SetPlayersRecord(tc.count)
			b.SetMonstersOnline(tc.count)
			b.SetNpcsOnline(tc.count)
			b.SetMapDimensions(math.MaxUint16+1, math.MaxUint32)
			b.SetPlayers([]world.PlayerInfo{
				{Name: "Alice", Vocation: math.MaxUint32, Level: 1 << 31},
				{Name: "Hidden", GhostUntil: world.StatusMillis(ck.now())},
				{Name: "Bob", Vocation: 1 << 31, Level: math.MaxUint32},
			})
			cfg := mkConfig(num(config.MaxPlayers, math.MinInt32), num(config.LoginPort, -65536))
			s := New(Deps{Config: cfg, Status: b, Now: ck.now})
			addr := startServer(t, s)
			xml := string(query(t, addr, []byte("\xff\xffinfo\x01")))
			for _, want := range []string{
				`port="-65536"`,
				`<players online="` + tc.text + `" max="-2147483648" peak="` + tc.text +
					`">Alice,4294967295,2147483648;Bob,2147483648,4294967295</players>`,
				`<monsters total="` + tc.text + `"/>`,
				`<npcs total="` + tc.text + `"/>`,
				`width="65536" height="4294967295"`,
			} {
				if !strings.Contains(xml, want) {
					t.Errorf("XML without %q: %s", want, xml)
				}
			}
			want := cat(
				[]byte{0x10}, lstr(""), lstr(""), lstr("-65536"),
				[]byte{0x20}, u32(tc.count), u32(0x80000000), u32(tc.count),
				[]byte{0x30}, lstr(""), lstr(""), []byte{0, 0, 0xff, 0xff},
				[]byte{0x21}, u32(2), lstr("Alice"), u32(0x80000000), lstr("Bob"), u32(0xffffffff),
			)
			if got := query(t, addr, []byte{0xff, 0x01, 0x39, 0xff}); !bytes.Equal(got, cat([]byte{byte(len(want)), 0}, want)) {
				t.Errorf("blocks 0x10/20/30/21: %x, expected body %x", got, want)
			}
		})
	}
}

func TestStatus_UptimeUint32Width(t *testing.T) {
	b := world.NewStatusBoard(time.Unix(0, 0))
	ck := &clock{}
	s := New(Deps{Config: mkConfig(), Status: b, Now: ck.now})
	addr := startServer(t, s)
	for _, tc := range []struct {
		ms   int64
		low  uint32
		text string
	}{
		{-1000, 0, "0"},
		{-999, 0, "0"},
		{999, 0, "0"},
		{1000, 1, "1"},
		{int64(math.MaxUint32)*1000 + 999, math.MaxUint32, "4294967295"},
		{(int64(math.MaxUint32) + 1) * 1000, 0, "0"},
		{(int64(math.MaxUint32) + 2) * 1000, 1, "1"},
	} {
		ck.mu.Lock()
		ck.t = time.UnixMilli(tc.ms)
		ck.mu.Unlock()
		if got := uptimeAttr(t, string(query(t, addr, []byte("\xff\xffinfo")))); got != tc.text {
			t.Errorf("XML in %d ms: uptime %q, expected %q", tc.ms, got, tc.text)
		}
		want := cat([]byte{15, 0, 0x12}, lstr(""), lstr(""), lstr(""), u32(0), u32(tc.low))
		if got := query(t, addr, []byte{0xff, 0x01, 0x04, 0}); !bytes.Equal(got, want) {
			t.Errorf("0x12 in %d ms: %x, expected %x", tc.ms, got, want)
		}
	}
}

func TestStatus_FlagsEncoding(t *testing.T) {
	s, b, _ := testServer(t, 0)
	b.SetPlayers([]world.PlayerInfo{
		{Name: "Alice", Vocation: 4, Level: 20},
		{Name: "Hidden", Ghost: true},
	})
	addr := startServer(t, s)
	for _, extra := range [][]byte{nil, {0}, {1}, {2}, {0x80}, {0xff}} {
		resp := query(t, addr, cat([]byte("\xff\xffinfo"), extra))
		show := len(extra) == 1 && extra[0] == 1
		if bytes.Contains(resp, []byte("Alice,4,20")) != show || bytes.Contains(resp, []byte("Hidden")) {
			t.Errorf("flag XML %x: unexpected list in %s", extra, resp)
		}
	}

	name := lstr("Alice")
	all := query(t, addr, cat([]byte{0xff, 0x01, 0xff, 0}, name))
	if len(all) <= 2 {
		t.Fatalf("mask 0x00ff without blocks: %x", all)
	}
	if got := query(t, addr, cat([]byte{0xff, 0x01, 0xff, 0xff}, name)); !bytes.Equal(got, all) {
		t.Errorf("0xffff returned others blocks that 0x00ff: %x", got)
	}
	if got := query(t, addr, []byte{0xff, 0x01, 0, 0xff}); !bytes.Equal(got, []byte{0, 0}) {
		t.Errorf("0xff00 emitted blocks: %x", got)
	}
	for _, tc := range []struct {
		name string
		want byte
	}{{"Alice", 1}, {"Hidden", 0}, {"Absent", 0}} {
		want := []byte{2, 0, 0x22, tc.want}
		if got := query(t, addr, cat([]byte{0xff, 0x01, 0x40, 0x80}, lstr(tc.name))); !bytes.Equal(got, want) {
			t.Errorf("0x22 %q: %x, expected %x", tc.name, got, want)
		}
	}
}

func TestStatus_TimeoutInt32Width(t *testing.T) {
	for _, timeout := range []int32{math.MinInt32, math.MaxInt32} {
		s, _, ck, _ := freshServer(t, timeout)
		if !s.allow(1) {
			t.Fatal("first query refused")
		}
		ck.advance((time.Duration(timeout) - 1) * time.Millisecond)
		if s.allow(1) {
			t.Errorf("timeout %d: query permitida 1 ms before the limit", timeout)
		}
		ck.advance(time.Millisecond)
		if !s.allow(1) {
			t.Errorf("timeout %d: query refused on equality", timeout)
		}
	}
}

func TestStatus_XMLCStringTruncation(t *testing.T) {
	b, ck := newStatus(0)
	b.SetPlayers([]world.PlayerInfo{{Name: "Alice", Level: 10}, {Name: "Bob"}})
	cfg := mkConfig(str(config.ServerName, "A\x00B"), str(config.Motd, "C\x00D"))
	s := New(Deps{Config: cfg, Status: b, Now: ck.now})
	addr := startServer(t, s)
	got := string(query(t, addr, []byte("\xff\xffinfo\x01")))
	for _, want := range []string{`servername="A"`, ">Alice,0,10;Bob,0,0</players>", "<motd>C</motd></tsqp>\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("XML without %q: %q", want, got)
		}
	}
}

func TestStatus_StringByteLimits(t *testing.T) {
	const limit = 8192
	b, ck := newStatus(0)
	s := New(Deps{Config: mkConfig(), Status: b, Now: ck.now})
	addr := startServer(t, s)
	name := strings.Repeat("é", limit/2)
	for _, tc := range []struct {
		input string
		want  []byte
	}{{name, lstr(name)}, {name + "x", nil}} {
		s.d.Config.Store(mkConfig(str(config.ServerName, tc.input)).Load())
		body := cat([]byte{0x10}, tc.want, lstr(""), lstr("0"))
		frame := cat([]byte{byte(len(body)), byte(len(body) >> 8)}, body)
		got := query(t, addr, []byte{0xff, 0x01, 0x01, 0})
		if !bytes.Equal(got, frame) {
			t.Errorf("0x10 with name of %d bytes: frame of %d bytes, expected %d bytes and prefix u16", len(tc.input), len(got), len(frame))
		}
	}

	s.d.Config.Store(mkConfig().Load())
	padding := limit - len(s.StatusString(false))
	for _, n := range []int{padding, padding + 1} {
		s.d.Config.Store(mkConfig(str(config.Motd, strings.Repeat("a", n))).Load())
		got := query(t, addr, []byte("\xff\xffinfo"))
		if n == padding && (len(got) != limit || !bytes.HasSuffix(got, []byte("</motd></tsqp>\n"))) {
			t.Errorf("XML at the limit: %d bytes, expected a document of %d bytes", len(got), limit)
		}
		if n > padding && (len(got) == 0 || len(got) > limit || !bytes.HasSuffix(got, []byte("</motd></tsqp>\n"))) {
			t.Errorf("XML above of the limit: %d bytes, expected corte until %d", len(got), limit)
		}
	}
}

func TestStatus_XMLPlayerListFits(t *testing.T) {
	board, clock := newStatus(0)
	players := statusListPlayers(500)
	board.SetPlayers(players)
	s := New(Deps{Config: mkConfig(str(config.Motd, "Welcome")), Status: board, Now: clock.now})
	doc := s.StatusString(true)
	if len(doc) > netmsg.MaxStringSize {
		t.Fatalf("XML is %d bytes, want at most %d", len(doc), netmsg.MaxStringSize)
	}
	var reply struct {
		XMLName xml.Name `xml:"tsqp"`
		Players string   `xml:"players"`
		Motd    string   `xml:"motd"`
	}
	if err := xml.Unmarshal([]byte(doc), &reply); err != nil {
		t.Fatalf("invalid status XML: %v", err)
	}
	if reply.Players == "" || reply.Motd != "Welcome" {
		t.Fatal("status XML is missing players or MOTD")
	}
	entries := strings.Split(reply.Players, ";")
	if len(entries) >= len(players)-1 {
		t.Fatalf("expected a truncated player list, got %d entries", len(entries))
	}
	for i, entry := range entries {
		pl := players[i+1]
		if want := fmt.Sprintf("%s,%d,%d", pl.Name, pl.Vocation, pl.Level); entry != want {
			t.Fatalf("player %d = %q, want %q", i, entry, want)
		}
	}
	if len(doc)+len(";Player 000 &amp; caf&#xE9; explorer,4,100") <= netmsg.MaxStringSize {
		t.Fatal("another full player could fit in the XML")
	}
}

func TestStatus_XMLPlayerListWithOversizedMetadata(t *testing.T) {
	board, clock := newStatus(0)
	board.SetPlayers([]world.PlayerInfo{{Name: "Alice", Vocation: 4, Level: 20}})
	cfg := mkConfig(str(config.Motd, strings.Repeat("a", netmsg.MaxStringSize)))
	s := New(Deps{Config: cfg, Status: board, Now: clock.now})
	doc := s.StatusString(true)
	var reply struct {
		XMLName xml.Name `xml:"tsqp"`
		Players string   `xml:"players"`
	}
	if err := xml.Unmarshal([]byte(doc), &reply); err != nil {
		t.Fatalf("invalid status XML: %v", err)
	}
	if len(doc) > netmsg.MaxStringSize || reply.Players != "Alice,4,20" {
		t.Fatalf("status XML has %d bytes and players %q", len(doc), reply.Players)
	}
}

func TestStatus_BinaryPlayerListCountFits(t *testing.T) {
	board, clock := newStatus(0)
	players := statusListPlayers(800)
	board.SetPlayers(players)
	s := New(Deps{Config: mkConfig(), Status: board, Now: clock.now})
	out := netmsg.GetOutputMessage()
	defer out.Release()
	s.GetInfo(RequestExtPlayersInfo, out, nil)
	msg := netmsg.NewNetworkMessage()
	copy(msg.BodyBuffer(), out.Payload())
	msg.SetReceived(int(out.Size()))
	if op := msg.GetU8(); op != 0x21 {
		t.Fatalf("opcode = %#x, want 0x21", op)
	}
	count := msg.GetU32()
	decoded := 0
	for msg.Remaining() > 0 {
		name, level := msg.GetString(), msg.GetU32()
		if msg.Overrun() || decoded+1 >= len(players) {
			t.Fatalf("unexpected or incomplete player entry at %d", decoded)
		}
		want := players[decoded+1]
		if name != want.Name || level != want.Level {
			t.Fatalf("player %d = %q/%d, want %q/%d", decoded, name, level, want.Name, want.Level)
		}
		decoded++
	}
	if decoded == 0 || decoded >= len(players)-1 || count != uint32(decoded) {
		t.Fatalf("count = %d, decoded = %d, want matching counts and a truncated list", count, decoded)
	}
	if size, _ := netmsg.StringFieldsSize(4, players[decoded+1].Name); out.HasSpace(size) {
		t.Fatal("another full player could fit in the binary frame")
	}
}

func TestStatusProtocolIgnoresClientEncoding(t *testing.T) {
	const text = "A\u00e7\u00e3o \u2014 ok"
	path := filepath.Join(t.TempDir(), "config.lua")
	if err := os.WriteFile(path, []byte("clientEncoding = \"latin1\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ClientEncoding() != config.ClientEncodingLatin1 {
		t.Fatalf("encoding = %s, want latin1", cfg.ClientEncoding())
	}
	for _, set := range []cfgSet{
		str(config.Ip, "127.0.0.1"), str(config.ServerName, text), num(config.LoginPort, 7171),
		str(config.Location, "Brazil"), str(config.Url, "http://otland.net"), str(config.OwnerName, "Owner"),
		str(config.OwnerEmail, "o@e.com"), num(config.MaxPlayers, 100), str(config.MapName, "forgotten"),
		str(config.MapAuthor, "Komic"), str(config.Motd, text),
	} {
		cfg = set(cfg)
	}
	b, ck := newStatus(90 * time.Second)
	b.SetMapDimensions(32768, 32768)
	s := New(Deps{Config: config.NewHolder(cfg), Status: b, Now: ck.now})
	xml := s.StatusString(false)
	if !strings.Contains(xml, "&#xE7;") || !strings.Contains(xml, "&#x2014;") || strings.Contains(xml, "&#xFFFD;") {
		t.Fatalf("status XML did not keep the UTF-8 text:\n%s", xml)
	}
	out := netmsg.GetOutputMessage()
	t.Cleanup(out.Release)
	s.GetInfo(RequestBasicServerInfo|RequestMiscServerInfo, out, nil)
	if !bytes.Contains(out.OutputBuffer(), []byte(text)) {
		t.Fatalf("binary status lost the original text: %x", out.OutputBuffer())
	}
}

// coldStatus renders with an empty cache over the same inputs.
func coldStatus(s *Server, sendPlayers bool) string { return New(s.d).StatusString(sendPlayers) }

func cachedAt(s *Server, sendPlayers bool) time.Time {
	slot := 0
	if sendPlayers {
		slot = 1
	}
	s.xmlMu.Lock()
	defer s.xmlMu.Unlock()
	return s.xmlCache[slot].builtAt
}

func TestStatusXMLCacheReuse(t *testing.T) {
	changed := func(f func(b *world.StatusBoard)) func(*Server, *world.StatusBoard) {
		return func(_ *Server, b *world.StatusBoard) { f(b) }
	}
	tests := []struct {
		name        string
		sendPlayers bool
		offset      time.Duration // Clock movement before the first query.
		elapsed     time.Duration // Clock movement between the two queries.
		change      func(s *Server, b *world.StatusBoard)
		wantHit     bool
	}{
		{name: "1 ms later, no list", elapsed: time.Millisecond, wantHit: true},
		{name: "1 ms later, list", sendPlayers: true, elapsed: time.Millisecond, wantHit: true},
		{name: "999 ms later in the same second, list", sendPlayers: true, elapsed: 999 * time.Millisecond, wantHit: true},
		{name: "one second later", elapsed: time.Second},
		{name: "clock stepped back 1 ms", elapsed: -time.Millisecond},
		{name: "clock stepped back inside one millisecond", offset: 500 * time.Microsecond, elapsed: -200 * time.Microsecond},
		{name: "players online changed", elapsed: time.Millisecond, change: changed(func(b *world.StatusBoard) { b.SetPlayersOnline(3) })},
		{name: "record changed", elapsed: time.Millisecond, change: changed(func(b *world.StatusBoard) { b.SetPlayersRecord(10) })},
		{name: "monsters changed", elapsed: time.Millisecond, change: changed(func(b *world.StatusBoard) { b.SetMonstersOnline(1) })},
		{name: "npcs changed", elapsed: time.Millisecond, change: changed(func(b *world.StatusBoard) { b.SetNpcsOnline(1) })},
		{name: "map width changed", elapsed: time.Millisecond, change: changed(func(b *world.StatusBoard) { b.SetMapDimensions(1, 32768) })},
		{name: "map height changed", elapsed: time.Millisecond, change: changed(func(b *world.StatusBoard) { b.SetMapDimensions(32768, 1) })},
		{name: "list republished, list requested", sendPlayers: true, elapsed: time.Millisecond,
			change: changed(func(b *world.StatusBoard) { b.SetPlayers(b.Players()) })},
		{name: "list republished, list not requested", elapsed: time.Millisecond, wantHit: true,
			change: changed(func(b *world.StatusBoard) { b.SetPlayers(b.Players()) })},
		{name: "config reloaded", elapsed: time.Millisecond, change: func(s *Server, _ *world.StatusBoard) {
			s.d.Config.Store(mkConfig(str(config.ServerName, "Other"), num(config.LoginPort, 7171)).Load())
		}},
		{name: "software identity changed", elapsed: time.Millisecond, change: func(*Server, *world.StatusBoard) {
			old := SoftwareName
			SoftwareName = "Other"
			t.Cleanup(func() { SoftwareName = old })
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, b, ck := testServer(t, 0)
			ck.advance(tt.offset)
			first := s.StatusString(tt.sendPlayers)
			built := cachedAt(s, tt.sendPlayers)
			if built.IsZero() {
				t.Fatal("first query stored nothing")
			}
			if first != coldStatus(s, tt.sendPlayers) {
				t.Fatal("cached document differs from a cold build")
			}
			ck.advance(tt.elapsed)
			if tt.change != nil {
				tt.change(s, b)
			}
			got := s.StatusString(tt.sendPlayers)
			if hit := cachedAt(s, tt.sendPlayers).Equal(built); hit != tt.wantHit {
				t.Fatalf("hit = %v, want %v", hit, tt.wantHit)
			}
			if want := coldStatus(s, tt.sendPlayers); got != want {
				t.Fatalf("answer differs from a cold build:\n%q\n%q", got, want)
			}
			if tt.wantHit && got != first {
				t.Fatal("a hit changed the bytes")
			}
		})
	}
}

func TestStatusXMLCacheSecondRollover(t *testing.T) {
	s, _, ck := testServer(t, 0)
	ck.advance(500 * time.Millisecond) // 90.5 s of uptime.
	before := s.StatusString(false)
	ck.advance(600 * time.Millisecond) // 91.1 s: younger than a second, next uptime second.
	after := s.StatusString(false)
	if !strings.Contains(before, `uptime="90"`) || !strings.Contains(after, `uptime="91"`) {
		t.Fatalf("uptime did not roll over:\n%s\n%s", before, after)
	}
}

func TestStatusXMLCacheKeepsModesApart(t *testing.T) {
	s, _, ck := testServer(t, 0)
	plain, listed := s.StatusString(false), s.StatusString(true)
	if plain == listed || !strings.Contains(listed, ">Alice,4,20;Alfred,8,8;Bob,1,15</players>") {
		t.Fatalf("modes were mixed:\n%s\n%s", plain, listed)
	}
	plainAt, listedAt := cachedAt(s, false), cachedAt(s, true)
	ck.advance(100 * time.Millisecond)
	if s.StatusString(true) != listed || s.StatusString(false) != plain {
		t.Fatal("alternating modes changed the bytes")
	}
	if !cachedAt(s, false).Equal(plainAt) || !cachedAt(s, true).Equal(listedAt) {
		t.Fatal("alternating modes evicted a slot")
	}
}

func TestStatusXMLCacheGhostDeadline(t *testing.T) {
	tests := []struct {
		name       string
		players    func(nowMS int64) []world.PlayerInfo
		advance    []time.Duration // Steps after the first query, each followed by one.
		wantHidden []bool          // Whether Alfred is hidden after the first query and after each step.
		wantHit    []bool          // Whether each step reused the document.
	}{
		{
			name: "finite ghost reappears inside the second",
			players: func(now int64) []world.PlayerInfo {
				return []world.PlayerInfo{{Name: "Alice", Level: 20, Vocation: 4}, {Name: "Alfred", Level: 8, Vocation: 8, GhostUntil: now + 10}}
			},
			advance:    []time.Duration{9 * time.Millisecond, time.Millisecond, time.Millisecond},
			wantHidden: []bool{true, true, true, false},
			wantHit:    []bool{true, true, false},
		},
		{
			name: "earliest of two deadlines decides",
			players: func(now int64) []world.PlayerInfo {
				return []world.PlayerInfo{
					{Name: "Alice", Level: 20, Vocation: 4, GhostUntil: now + 50},
					{Name: "Alfred", Level: 8, Vocation: 8, GhostUntil: now + 10},
				}
			},
			advance:    []time.Duration{10 * time.Millisecond, time.Millisecond},
			wantHidden: []bool{true, true, false},
			wantHit:    []bool{true, false},
		},
		{
			name: "permanent ghost never reappears",
			players: func(now int64) []world.PlayerInfo {
				return []world.PlayerInfo{{Name: "Alice", Level: 20, Vocation: 4}, {Name: "Alfred", Level: 8, Vocation: 8, Ghost: true, GhostUntil: now + 10}}
			},
			advance:    []time.Duration{11 * time.Millisecond},
			wantHidden: []bool{true, true},
			wantHit:    []bool{true},
		},
		{
			name: "expired deadline is shown and reused",
			players: func(now int64) []world.PlayerInfo {
				return []world.PlayerInfo{{Name: "Alice", Level: 20, Vocation: 4}, {Name: "Alfred", Level: 8, Vocation: 8, GhostUntil: now - 1}}
			},
			advance:    []time.Duration{500 * time.Millisecond},
			wantHidden: []bool{false, false},
			wantHit:    []bool{true},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, b, ck := testServer(t, 0)
			b.SetPlayers(tt.players(world.StatusMillis(ck.now())))
			check := func(step int, wantHidden bool) {
				t.Helper()
				got := s.StatusString(true)
				if hidden := !strings.Contains(got, "Alfred"); hidden != wantHidden {
					t.Fatalf("step %d: hidden = %v, want %v:\n%s", step, hidden, wantHidden, got)
				}
				if got != coldStatus(s, true) {
					t.Fatalf("step %d: differs from a cold build", step)
				}
			}
			check(0, tt.wantHidden[0])
			for i, d := range tt.advance {
				built := cachedAt(s, true)
				ck.advance(d)
				check(i+1, tt.wantHidden[i+1])
				if hit := cachedAt(s, true).Equal(built); hit != tt.wantHit[i] {
					t.Fatalf("step %d: hit = %v, want %v", i+1, hit, tt.wantHit[i])
				}
			}
		})
	}
}

func TestStatusXMLCacheListAtTheLimit(t *testing.T) {
	board, ck := newStatus(0)
	board.SetPlayers(statusListPlayers(500))
	s := New(Deps{Config: mkConfig(str(config.Motd, "Welcome")), Status: board, Now: ck.now})
	cold := s.StatusString(true)
	built := cachedAt(s, true)
	if len(cold) > netmsg.MaxStringSize {
		t.Fatalf("XML is %d bytes, want at most %d", len(cold), netmsg.MaxStringSize)
	}
	ck.advance(900 * time.Millisecond)
	if hot := s.StatusString(true); hot != cold || !cachedAt(s, true).Equal(built) {
		t.Fatal("a list cut at the size limit was not reused byte for byte")
	}
}

func TestStatusXMLCacheNeedsAPublishedListView(t *testing.T) {
	type plainBoard struct{ Board } // Hides the optional view method.
	b, ck := newStatus(90 * time.Second)
	b.SetPlayers([]world.PlayerInfo{{Name: "Alice", Level: 20, Vocation: 4}})
	s := New(Deps{Config: mkConfig(num(config.MaxPlayers, 100)), Status: plainBoard{b}, Now: ck.now})
	if _, ok := s.d.Status.(playersViewer); ok {
		t.Fatal("the wrapper still offers a list view")
	}
	one := s.StatusString(true)
	b.SetPlayers([]world.PlayerInfo{{Name: "Bob", Level: 8, Vocation: 1}})
	two := s.StatusString(true)
	if !strings.Contains(one, ">Alice,4,20<") || !strings.Contains(two, ">Bob,1,8<") {
		t.Fatalf("list was not read again:\n%s\n%s", one, two)
	}
	if !cachedAt(s, true).IsZero() {
		t.Fatal("a list without a view was cached")
	}
	s.StatusString(false)
	if cachedAt(s, false).IsZero() {
		t.Fatal("the document without a list should still be cached")
	}
}

func TestStatusXMLCacheAfterRefusedQuery(t *testing.T) {
	s, _, ck := testServer(t, 1000)
	ep := startServer(t, s)
	want := coldStatus(s, true)
	if got := string(query(t, ep, []byte("\xff\xffinfo\x01"))); got != want {
		t.Fatalf("first answer:\n%q\n%q", got, want)
	}
	built := cachedAt(s, true)
	ck.advance(100 * time.Millisecond)
	if got := query(t, ep, []byte("\xff\xffinfo\x01")); len(got) != 0 {
		t.Fatalf("refused query got %q from a cached document", got)
	}
	if !cachedAt(s, true).Equal(built) {
		t.Fatal("a refused query touched the cache")
	}
	ck.advance(time.Second)
	if got := string(query(t, ep, []byte("\xff\xffinfo\x01"))); got != coldStatus(s, true) || !strings.Contains(got, `uptime="91"`) {
		t.Fatalf("answer after the timeout:\n%q", got)
	}
}

func TestStatusXMLCacheLeavesBinaryAlone(t *testing.T) {
	s, _, _ := testServer(t, 0)
	ep := startServer(t, s)
	req := []byte{0xFF, 0x01, 0xFF, 0x00}
	cold := query(t, ep, req)
	s.StatusString(true)
	s.StatusString(false)
	if hot := query(t, ep, req); !bytes.Equal(hot, cold) || len(cold) == 0 {
		t.Fatalf("binary reply changed after caching XML:\n%x\n%x", hot, cold)
	}
	if got := query(t, ep, []byte("\xff\xffinfo\x01")); string(got) != coldStatus(s, true) {
		t.Fatalf("XML after binary queries differs:\n%q", got)
	}
}

func TestStatusXMLCacheConcurrentQueries(t *testing.T) {
	s, b, ck := testServer(t, 0)
	var wg sync.WaitGroup
	for w := 0; w < 4; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				for _, send := range []bool{false, true} {
					if doc := s.StatusString(send); !strings.HasPrefix(doc, "<?xml") || !strings.HasSuffix(doc, "</tsqp>\n") {
						t.Errorf("malformed document %q", doc)
						return
					}
				}
			}
		}()
	}
	for i := 0; i < 200; i++ {
		b.SetPlayersOnline(uint32(i))
		b.SetPlayers([]world.PlayerInfo{{Name: "Alice", Level: uint32(i), Vocation: 4}})
		ck.advance(3 * time.Millisecond)
	}
	wg.Wait()
	if got := s.StatusString(true); got != coldStatus(s, true) {
		t.Fatal("final document is stale")
	}
}

func TestStatusXMLCacheHitDoesNotAllocate(t *testing.T) {
	s, _, _ := testServer(t, 0)
	for _, send := range []bool{false, true} {
		s.StatusString(send)
		if allocs := testing.AllocsPerRun(100, func() { s.StatusString(send) }); allocs != 0 {
			t.Errorf("sendPlayers=%v: hit allocated %v times", send, allocs)
		}
	}
}

func BenchmarkStatusString(b *testing.B) {
	for _, tc := range []struct {
		name        string
		sendPlayers bool
		players     int
		hit         bool
	}{
		{name: "hit/no list", players: 50, hit: true},
		{name: "miss/no list", players: 50},
		{name: "hit/list 50", sendPlayers: true, players: 50, hit: true},
		{name: "miss/list 50", sendPlayers: true, players: 50},
		{name: "hit/list 500", sendPlayers: true, players: 500, hit: true},
		{name: "miss/list 500", sendPlayers: true, players: 500},
	} {
		b.Run(tc.name, func(b *testing.B) {
			board, ck := newStatus(90 * time.Second)
			board.SetPlayers(statusListPlayers(tc.players))
			s := New(Deps{Config: mkConfig(str(config.Motd, "Welcome")), Status: board, Now: ck.now})
			s.StatusString(tc.sendPlayers)
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				if !tc.hit {
					ck.advance(time.Second) // Each query is older than the reuse window.
				}
				s.StatusString(tc.sendPlayers)
			}
		})
	}
}
