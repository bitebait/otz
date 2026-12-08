// SPDX-License-Identifier: GPL-3.0-or-later

package protomanager

import (
	"bytes"
	"crypto/sha1"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/dispatch"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/netmsg"
	"github.com/bitebait/otz/internal/server"
	"github.com/bitebait/otz/internal/server/servertest"
	"github.com/bitebait/otz/internal/testclient"
	"github.com/bitebait/otz/internal/textlog"
	"github.com/bitebait/otz/internal/world"
)

type fakeWorld struct {
	users        []world.ManagerUser
	channels     []world.ManagerChannel
	channelUsers []uint32
}

func (w fakeWorld) ManagerUsers() []world.ManagerUser {
	if w.users != nil {
		return w.users
	}
	return []world.ManagerUser{{ID: 1, Name: "Alice"}, {ID: 7, Name: "Bob"}}
}
func (fakeWorld) ManagerUser(id uint32) (world.ManagerUser, bool) {
	return world.ManagerUser{ID: 7, Group: 4, Vocation: 5, Level: 1000, MagicLevel: 12}, id == 7
}
func (w fakeWorld) ManagerChannels() []world.ManagerChannel {
	if w.channels != nil {
		return w.channels
	}
	return []world.ManagerChannel{
		{ID: 5, Name: "World", Flags: 0x8030, Users: 1},
		{ID: 8, Name: "RL-Chat"},
		{ID: 9, Name: "Help"},
	}
}
func (w fakeWorld) ManagerChannelUsers(ch uint16) ([]uint32, bool) {
	if w.channelUsers != nil {
		return w.channelUsers, ch == 5 || ch == 8 || ch == 9
	}
	return []uint32{7}, ch == 5 || ch == 8 || ch == 9
}
func (fakeWorld) ManagerTalk(ch uint16, name string, class enums.SpeakClasses, text string) bool {
	return ch == 5 && name == "Alice" && class == enums.SPEAK_CHANNEL_Y && text == "oi"
}

func managerEnv(t *testing.T, cfgText string, now func() time.Time) (*Server, *dispatch.Queue, string, string) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "config.lua")
	if err := os.WriteFile(path, []byte("managerLocalhostOnly=false\nencryptionType='plain'\n"+cfgText), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	logger := textlog.New(textlog.Options{LogsDir: dir + string(os.PathSeparator)})
	if err := logger.Open(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(logger.Close)
	var mgr *Server
	q := dispatch.New(dispatch.Options{AfterTask: func() { mgr.EndFrame() }})
	st := world.NewStatusBoard()
	st.SetState(world.GAMESTATE_NORMAL)
	mgr = New(Deps{Queue: q, World: fakeWorld{}, Status: st, Config: config.NewHolder(cfg), Now: now,
		ExecuteLua: func(s string) bool { return s == "local x = 1" }})
	done := make(chan struct{})
	go func() { q.Run(); close(done) }()
	mux := server.NewManager(server.Options{Log: logger, PoisonRecv: true, Listen: func(netip.AddrPort) (net.Listener, error) {
		return net.Listen("tcp4", "127.0.0.1:0")
	}})
	t.Cleanup(func() { mux.Stop(); mux.Wait(); q.Shutdown(); <-done })
	if err := mux.AddLoopback(mgr.Service(), 7175); err != nil {
		t.Fatal(err)
	}
	return mgr, q, mux.Addrs()[0].String(), filepath.Join(dir, "admin.log")
}

func dialManager(t *testing.T, addr string) *testclient.Manager {
	t.Helper()
	c, err := testclient.DialManager(addr, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func wantFrame(t *testing.T, c *testclient.Manager, want []byte) {
	t.Helper()
	if got, err := c.Recv(); err != nil || !bytes.Equal(got, want) {
		t.Fatalf("frame % x, expected % x, error %v", got, want, err)
	}
}

func dialGreetedManager(t *testing.T, addr string) *testclient.Manager {
	t.Helper()
	c := dialManager(t, addr)
	wantFrame(t, c, textPacket([]byte{4, 1, 0, 0, 0}, "TFMANAGER"))
	return c
}

func expectManagerUsers(t *testing.T, c *testclient.Manager) {
	t.Helper()
	u := textPacket([]byte{8, 2, 0, 1, 0, 0, 0}, "Alice")
	wantFrame(t, c, textPacket(append(u, 7, 0, 0, 0), "Bob"))
}

func textPacket(b []byte, s string) []byte {
	return append(binary.LittleEndian.AppendUint16(b, uint16(len(s))), s...)
}

func sendPacket(t *testing.T, c *testclient.Manager, b ...byte) {
	t.Helper()
	if err := c.Raw(b...); err != nil {
		t.Fatal(err)
	}
}

func TestManagerWire(t *testing.T) {
	s, q, addr, _ := managerEnv(t, "managerPassword='Case'\nmanagerConnectionsLimit=1", nil)
	c := dialGreetedManager(t, addr)
	if _, err := dialManager(t, addr).Recv(); !errors.Is(err, io.EOF) {
		t.Fatalf("pre-login did not count for limit: %v", err)
	}
	sendPacket(t, c, textPacket([]byte{1}, "case")...)
	wantFrame(t, c, textPacket([]byte{3}, "Wrong password"))
	sendPacket(t, c, textPacket([]byte{1}, "Case")...)
	expectManagerUsers(t, c)
	sendPacket(t, c, 1)
	wantFrame(t, c, textPacket([]byte{3}, "Cannot login right now!"))
	sendPacket(t, c, 3)
	sendPacket(t, c, 4)
	wantFrame(t, c, []byte{6})
	channels := textPacket([]byte{12, 3, 0, 5, 0}, "World")
	channels = append(channels, 0x30, 0x80, 1, 0, 8, 0)
	channels = append(textPacket(channels, "RL-Chat"), 0, 0, 0, 0, 9, 0)
	channels = append(textPacket(channels, "Help"), 0, 0, 0, 0)
	sendPacket(t, c, 6, 7, 0, 0, 0)
	wantFrame(t, c, append([]byte{11, 7, 0, 0, 0, 4, 0, 0, 0, 5, 0, 0, 0, 0xE8, 3, 0, 0, 12, 0, 0, 0}, channels...))
	sendPacket(t, c, 6, 8, 0, 0, 0)
	wantFrame(t, c, append(textPacket([]byte{3}, "Player not found"), channels...))
	sendPacket(t, c, 7)
	wantFrame(t, c, channels)
	sendPacket(t, c, 8, 0, 0)
	wantFrame(t, c, textPacket([]byte{3}, "Invalid channel"))
	sendPacket(t, c, 8, 5, 0)
	wantFrame(t, c, []byte{13, 1, 0, 7, 0, 0, 0})
	q.Post(func() {
		s.PlayerAdded(7, "Bob")
		s.AddUser(7, 5)
		s.Talk(7, 5, enums.SPEAK_CHANNEL_Y, "oi")
		s.RemoveUser(7, 5)
		s.PlayerRemoved(7)
		s.Output("saída")
	})
	events := textPacket([]byte{9, 7, 0, 0, 0}, "Bob")
	events = append(events, 14, 7, 0, 0, 0, 5, 0)
	events = textPacket(append(events, 16, 7, 0, 0, 0, 5, 0, 7), "oi")
	events = append(events, 15, 7, 0, 0, 0, 5, 0, 10, 7, 0, 0, 0)
	wantFrame(t, c, textPacket(append(events, 7), "saída"))
	sendPacket(t, c, 9, 5, 0)
	wantFrame(t, c, []byte{2})
	q.Post(func() {
		s.AddUser(7, 5)
		s.RemoveUser(7, 9)
		s.Output("fim")
	})
	wantFrame(t, c, textPacket([]byte{7}, "fim"))
	talk := append(textPacket([]byte{10}, "Alice"), 5, 0, 7)
	sendPacket(t, c, textPacket(talk, "oi")...)
	wantFrame(t, c, []byte{2})
	sendPacket(t, c, textPacket([]byte{5}, "local x = 1")...)
	wantFrame(t, c, []byte{2})
	sendPacket(t, c, 0xFF)
	wantFrame(t, c, textPacket([]byte{1}, "Unknown command"))
	sendPacket(t, c, 2)
	wantFrame(t, c, textPacket([]byte{5}, "Bye, bye!"))
	if _, err := c.Recv(); !errors.Is(err, io.EOF) {
		t.Fatalf("BYE: %v", err)
	}
}

func TestManagerUserListFitsFrame(t *testing.T) {
	s, q, addr, _ := managerEnv(t, "managerPassword='pass'", nil)
	roster := make([]world.ManagerUser, 1200)
	for i := range roster {
		roster[i] = world.ManagerUser{ID: uint32(i + 1), Name: "Long Character Name " + strconv.Itoa(i+1)}
	}
	q.Post(func() { s.d.World = fakeWorld{users: roster} })
	c := dialGreetedManager(t, addr)
	sendPacket(t, c, textPacket([]byte{login}, "pass")...)
	frame, err := c.Recv()
	if err != nil {
		t.Fatal(err)
	}
	m := netmsg.NewNetworkMessage()
	copy(m.BodyBuffer(), frame)
	m.SetReceived(len(frame))
	if op := m.GetU8(); op != users {
		t.Fatalf("expected users opcode, got %d", op)
	}
	count := int(m.GetU16())
	received := 0
	for m.Remaining() > 0 {
		id, name := m.GetU32(), m.GetString()
		if m.Overrun() || received >= len(roster) || id != roster[received].ID || name != roster[received].Name {
			t.Fatalf("invalid user entry %d: ID %d, name %q", received, id, name)
		}
		received++
	}
	if received != count || received == 0 || received >= len(roster) {
		t.Fatalf("received %d users, count %d, full roster %d", received, count, len(roster))
	}
}

func recvManager(t *testing.T, c *testclient.Manager) *netmsg.NetworkMessage {
	t.Helper()
	frame, err := c.Recv()
	if err != nil {
		t.Fatal(err)
	}
	m := netmsg.NewNetworkMessage()
	copy(m.BodyBuffer(), frame)
	m.SetReceived(len(frame))
	return m
}

func TestManagerChannelUsersFitFrame(t *testing.T) {
	for _, n := range []int{3833, 3834} {
		t.Run(strconv.Itoa(n), func(t *testing.T) {
			s, q, addr, _ := managerEnv(t, "managerPassword='pass'", nil)
			ids := make([]uint32, n)
			for i := range ids {
				ids[i] = uint32(i + 1)
			}
			q.Post(func() { s.d.World = fakeWorld{channelUsers: ids} })
			c := dialGreetedManager(t, addr)
			sendPacket(t, c, textPacket([]byte{login}, "pass")...)
			expectManagerUsers(t, c)
			sendPacket(t, c, chatOpen, 5, 0)
			m := recvManager(t, c)
			if op := m.GetU8(); op != chatUsers {
				t.Fatalf("opcode %d", op)
			}
			count := int(m.GetU16())
			got := 0
			for m.Remaining() > 0 {
				id := m.GetU32()
				if m.Overrun() || got >= len(ids) || id != ids[got] {
					t.Fatalf("entry %d id %d overrun %v", got, id, m.Overrun())
				}
				got++
			}
			want := n
			if n == 3834 {
				want = 3833
			}
			if got != count || count != want {
				t.Fatalf("count %d decoded %d want %d", count, got, want)
			}
		})
	}
}

func TestManagerChatListFitsFrame(t *testing.T) {
	channels := make([]world.ManagerChannel, 1600)
	for i := range channels {
		channels[i] = world.ManagerChannel{ID: uint16(i + 1), Name: "ch", Flags: 1, Users: 2}
	}
	loginAnd := func(t *testing.T, w fakeWorld) (*Server, *dispatch.Queue, *testclient.Manager) {
		t.Helper()
		s, q, addr, _ := managerEnv(t, "managerPassword='pass'", nil)
		q.Post(func() { s.d.World = w })
		c := dialGreetedManager(t, addr)
		sendPacket(t, c, textPacket([]byte{login}, "pass")...)
		expectManagerUsers(t, c)
		return s, q, c
	}
	t.Run("count matches the channels that fit", func(t *testing.T) {
		_, _, c := loginAnd(t, fakeWorld{channels: channels})
		sendPacket(t, c, chatRequest)
		m := recvManager(t, c)
		if op := m.GetU8(); op != chatList {
			t.Fatalf("opcode %d", op)
		}
		count, got := decodeManagerChannels(t, m, channels)
		if count != got || count != 1533 {
			t.Fatalf("count %d decoded %d", count, got)
		}
	})
	t.Run("user info shares the frame", func(t *testing.T) {
		_, _, c := loginAnd(t, fakeWorld{channels: channels})
		sendPacket(t, c, userInfo, 7, 0, 0, 0)
		m := recvManager(t, c)
		wantPrefix := []byte{userData, 7, 0, 0, 0, 4, 0, 0, 0, 5, 0, 0, 0, 0xE8, 3, 0, 0, 12, 0, 0, 0}
		for i, b := range wantPrefix {
			if m.GetU8() != b {
				t.Fatalf("user data byte %d = %d, want %d", i, b, wantPrefix[i])
			}
		}
		if op := m.GetU8(); op != chatList {
			t.Fatalf("opcode %d", op)
		}
		count, got := decodeManagerChannels(t, m, channels)
		if count != got || count != 1531 {
			t.Fatalf("count %d decoded %d", count, got)
		}
	})
	t.Run("oversized name stops the prefix", func(t *testing.T) {
		list := []world.ManagerChannel{
			{ID: 5, Name: "World", Flags: 1, Users: 1},
			{ID: 8, Name: strings.Repeat("n", netmsg.MaxStringSize+1)},
			{ID: 9, Name: "Help"},
		}
		_, _, c := loginAnd(t, fakeWorld{channels: list})
		sendPacket(t, c, chatRequest)
		m := recvManager(t, c)
		if op := m.GetU8(); op != chatList {
			t.Fatalf("opcode %d", op)
		}
		count, got := decodeManagerChannels(t, m, list[:1])
		if count != 1 || got != 1 {
			t.Fatalf("count %d decoded %d", count, got)
		}
	})
}

func decodeManagerChannels(t *testing.T, m *netmsg.NetworkMessage, list []world.ManagerChannel) (count, got int) {
	t.Helper()
	count = int(m.GetU16())
	for m.Remaining() > 0 {
		id, name, flags, users := m.GetU16(), m.GetString(), m.GetU16(), m.GetU16()
		if m.Overrun() || got >= len(list) || id != list[got].ID || name != list[got].Name || flags != list[got].Flags || users != list[got].Users {
			t.Fatalf("channel %d = %d %q %d %d, overrun %v", got, id, name, flags, users, m.Overrun())
		}
		got++
	}
	return count, got
}

func TestManagerChannelSubscriptions(t *testing.T) {
	s, q, addr, _ := managerEnv(t, "managerPassword='pass'", nil)
	c := dialGreetedManager(t, addr)
	sendPacket(t, c, textPacket([]byte{login}, "pass")...)
	expectManagerUsers(t, c)
	sendPacket(t, c, chatOpen, 9, 0)
	wantFrame(t, c, []byte{chatUsers, 1, 0, 7, 0, 0, 0})
	q.Post(func() {
		s.Talk(7, 8, enums.SPEAK_CHANNEL_Y, "RL-Chat")
		s.AddUser(7, 1)
		s.Talk(7, 9, enums.SPEAK_CHANNEL_Y, "Help")
	})
	wantFrame(t, c, textPacket([]byte{chatMessage, 7, 0, 0, 0, 9, 0, byte(enums.SPEAK_CHANNEL_Y)}, "Help"))
	sendPacket(t, c, chatClose, 8, 0)
	wantFrame(t, c, []byte{success})
	q.Post(func() { s.AddUser(7, 9) })
	wantFrame(t, c, []byte{chatUserAdd, 7, 0, 0, 0, 9, 0})
}

func TestManagerOpcodeState(t *testing.T) {
	_, _, addr, _ := managerEnv(t, "managerPassword='pass'\nmanagerConnectionsLimit=12", nil)
	for _, tc := range []struct {
		name string
		body []byte
	}{
		{"logout", []byte{2}},
		{"keep_alive", []byte{3}},
		{"ping", []byte{4}},
		{"lua", textPacket([]byte{5}, "local x = 1")},
		{"user_info", []byte{6, 7, 0, 0, 0}},
		{"chat_list", []byte{7}},
		{"chat_open", []byte{8, 5, 0}},
		{"chat_close", []byte{9, 5, 0}},
		{"chat_talk", textPacket(append(textPacket([]byte{10}, "Alice"), 5, 0, 7), "oi")},
		{"unknown_zero", []byte{0}},
		{"unknown_67", []byte{67}},
	} {
		t.Run("before_login/"+tc.name, func(t *testing.T) {
			c := dialGreetedManager(t, addr)
			sendPacket(t, c, tc.body...)
			wantFrame(t, c, textPacket([]byte{1}, "You are not logged in"))
			if _, err := c.Recv(); !errors.Is(err, io.EOF) {
				t.Fatalf("expected EOF after rejected command, got %v", err)
			}
		})
	}

	c := dialGreetedManager(t, addr)
	sendPacket(t, c, textPacket([]byte{1}, "pass")...)
	expectManagerUsers(t, c)
	for _, tc := range []struct {
		name string
		body []byte
		want []byte
	}{
		{"unknown_zero", []byte{0}, textPacket([]byte{1}, "Unknown command")},
		{"unknown_67", []byte{67}, textPacket([]byte{1}, "Unknown command")},
		{"lua_failure", textPacket([]byte{5}, "return"), textPacket([]byte{3}, "Unable to reserve enviroment for Lua script")},
		{"chat_close_invalid", []byte{9, 6, 0}, textPacket([]byte{3}, "Invalid channel")},
		{"chat_talk_invalid", textPacket(append(textPacket([]byte{10}, "Alice"), 6, 0, 7), "oi"), textPacket([]byte{3}, "Invalid channel")},
		{"chat_talk_failure", textPacket(append(textPacket([]byte{10}, "Alice"), 5, 0, 7), "ola"), textPacket([]byte{3}, "Could not talk to channel")},
	} {
		t.Run("after_login/"+tc.name, func(t *testing.T) {
			sendPacket(t, c, tc.body...)
			wantFrame(t, c, tc.want)
			sendPacket(t, c, 4)
			wantFrame(t, c, []byte{6})
		})
	}
}

func TestManagerLuaOutputSharesResponseFrame(t *testing.T) {
	s, q, addr, _ := managerEnv(t, "managerPassword='pass'", nil)
	q.Post(func() {
		s.d.ExecuteLua = func(script string) bool {
			s.Output("a")
			s.Output("bc")
			return script == "success"
		}
	})
	c := dialGreetedManager(t, addr)
	sendPacket(t, c, textPacket([]byte{1}, "pass")...)
	expectManagerUsers(t, c)

	sendPacket(t, c, textPacket([]byte{5}, "success")...)
	wantFrame(t, c, []byte{0x07, 1, 0, 'a', 0x07, 2, 0, 'b', 'c', 0x02})
	sendPacket(t, c, textPacket([]byte{5}, "failure")...)
	wantFrame(t, c, textPacket([]byte{0x07, 1, 0, 'a', 0x07, 2, 0, 'b', 'c', 0x03},
		"Unable to reserve enviroment for Lua script"))
	sendPacket(t, c, 4)
	wantFrame(t, c, []byte{0x06})

	q.Post(func() {
		s.Output("fim")
		s.Shutdown()
	})
	wantFrame(t, c, textPacket([]byte{0x07}, "fim"))
	if _, err := c.Recv(); !errors.Is(err, io.EOF) {
		t.Fatalf("end of the session: %v", err)
	}
}

func TestManagerAdmissionBoundaries(t *testing.T) {
	t.Run("disabled", func(t *testing.T) {
		_, _, addr, _ := managerEnv(t, "managerPassword=''", nil)
		if _, err := dialManager(t, addr).Recv(); !errors.Is(err, io.EOF) {
			t.Fatalf("protocol disabled: %v", err)
		}
	})
	t.Run("timeout_and_attempts", func(t *testing.T) {
		var now atomic.Int64
		now.Store(100)
		_, _, addr, _ := managerEnv(t, "managerPassword='pass'\nmanagerConnectionsLimit=2", func() time.Time { return time.Unix(now.Load(), 0) })
		c := dialGreetedManager(t, addr)
		now.Add(30000)
		for range 4 {
			sendPacket(t, c, textPacket([]byte{1}, "wrong")...)
			wantFrame(t, c, textPacket([]byte{3}, "Wrong password"))
		}
		sendPacket(t, c, textPacket([]byte{1}, "pass")...)
		wantFrame(t, c, textPacket([]byte{1}, "Too many login attempts"))
		if _, err := c.Recv(); !errors.Is(err, io.EOF) {
			t.Fatalf("attempt limit: %v", err)
		}
		c = dialGreetedManager(t, addr)
		now.Add(30001)
		sendPacket(t, c, textPacket([]byte{1}, "pass")...)
		if _, err := c.Recv(); !errors.Is(err, io.EOF) {
			t.Fatalf("timeout: %v", err)
		}
	})
}

func TestManagerEncryptedPassword(t *testing.T) {
	_, _, addr, _ := managerEnv(t, "managerPassword='Case'\nencryptionType='sha1'", nil)
	c := dialGreetedManager(t, addr)
	digest := sha1.Sum([]byte("Case"))
	hash := hex.EncodeToString(digest[:])
	for _, password := range []string{"Case", strings.ToUpper(hash)} {
		if err := c.Login(password); err != nil {
			t.Fatal(err)
		}
		wantFrame(t, c, textPacket([]byte{3}, "Wrong password"))
	}
	if err := c.Login(hash); err != nil {
		t.Fatal(err)
	}
	expectManagerUsers(t, c)
}

func TestManagerLogsRespectConfigAndOmitCredentials(t *testing.T) {
	for _, setting := range []string{"true", "false"} {
		t.Run(setting, func(t *testing.T) {
			_, _, addr, logPath := managerEnv(t, "managerPassword='ValidSecret'\nmanagerLogs="+setting, nil)
			c := dialGreetedManager(t, addr)
			sendPacket(t, c, textPacket([]byte{1}, "RejectedSecret")...)
			wantFrame(t, c, textPacket([]byte{3}, "Wrong password"))
			sendPacket(t, c, textPacket([]byte{1}, "ValidSecret")...)
			expectManagerUsers(t, c)
			sendPacket(t, c, textPacket([]byte{5}, "local x = 1")...)
			wantFrame(t, c, []byte{2})
			sendPacket(t, c, textPacket([]byte{5}, "local private = 2")...)
			wantFrame(t, c, textPacket([]byte{3}, "Unable to reserve enviroment for Lua script"))
			sendPacket(t, c, 2)
			wantFrame(t, c, textPacket([]byte{5}, "Bye, bye!"))
			data, err := os.ReadFile(logPath)
			if err != nil {
				t.Fatal(err)
			}
			for _, event := range []string{"Login failed due to wrong password", "Logged in, sending users",
				"Executed Lua script", "Unable to reserve enviroment for Lua script", "Logout"} {
				present := bytes.Contains(data, []byte("MANAGER 127.0.0.1: "+event))
				if present != (setting == "true") {
					t.Errorf("event %q present=%t with managerLogs=%s", event, present, setting)
				}
			}
			for _, secret := range []string{"RejectedSecret", "ValidSecret", "local x", "local private"} {
				if bytes.Contains(data, []byte(secret)) {
					t.Error("admin.log contains credential or text Lua")
				}
			}
		})
	}
}

const managerPassword = "pass"

// recordingWorld counts the calls that reach the game, so the fuzzer can prove which requests were
// authenticated. Channels 5 and 7 exist, as in the package fixtures.
type recordingWorld struct{ users, other, talks atomic.Int32 }

func (w *recordingWorld) ManagerUsers() []world.ManagerUser {
	w.users.Add(1)
	return []world.ManagerUser{{ID: 1, Name: "Alice"}}
}

func (w *recordingWorld) ManagerUser(id uint32) (world.ManagerUser, bool) {
	w.other.Add(1)
	return world.ManagerUser{ID: 7}, id == 7
}

func (w *recordingWorld) ManagerChannels() []world.ManagerChannel {
	w.other.Add(1)
	return []world.ManagerChannel{{ID: 5, Name: "World"}, {ID: 7, Name: "Help"}}
}

func (w *recordingWorld) ManagerChannelUsers(ch uint16) ([]uint32, bool) {
	w.other.Add(1)
	return []uint32{7}, ch == 5 || ch == 7
}

func (w *recordingWorld) ManagerTalk(uint16, string, enums.SpeakClasses, string) bool {
	w.talks.Add(1)
	return true
}

type managerHarness struct {
	q    *dispatch.Queue
	addr string
	net  *servertest.Network
	w    *recordingWorld
	lua  *atomic.Int32
}

func startManager(t *testing.T) managerHarness {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "config.lua")
	cfgText := "managerLocalhostOnly=false\nencryptionType='plain'\nmanagerPassword='" + managerPassword + "'\n"
	if err := os.WriteFile(path, []byte(cfgText), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	logger := textlog.New(textlog.Options{LogsDir: dir + string(os.PathSeparator)})
	if err := logger.Open(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(logger.Close)
	var mgr *Server
	q := dispatch.New(dispatch.Options{AfterTask: func() { mgr.EndFrame() }})
	st := world.NewStatusBoard()
	st.SetState(world.GAMESTATE_NORMAL)
	spy, lua := &recordingWorld{}, &atomic.Int32{}
	mgr = New(Deps{Queue: q, World: spy, Status: st, Config: config.NewHolder(cfg),
		ExecuteLua: func(string) bool { lua.Add(1); return true }})
	done := make(chan struct{})
	go func() { q.Run(); close(done) }()
	netw := servertest.New()
	mux := server.NewManager(server.Options{Log: logger, PoisonRecv: true, Listen: func(netip.AddrPort) (net.Listener, error) {
		return netw.Listen(netip.MustParseAddr("127.0.0.1"))
	}})
	t.Cleanup(func() { mux.Stop(); mux.Wait(); q.Shutdown(); <-done })
	if err := mux.AddLoopback(mgr.Service(), 7175); err != nil {
		t.Fatal(err)
	}
	return managerHarness{q: q, addr: mux.Addrs()[0].String(), net: netw, w: spy, lua: lua}
}

func decodeManagerRequest(body []byte) request {
	m := netmsg.NewNetworkMessage()
	copy(m.BodyBuffer(), body)
	m.SetReceived(len(body))
	return readRequest(m)
}

// FuzzManagerSession replays a request script against a live manager session and compares the
// effects on the game (Lua runs, chat talks, user lists) with an independent model of the
// authentication gate: only an authenticated session may reach the game.
func FuzzManagerSession(f *testing.F) {
	f.Add([]byte{})
	f.Add([]byte{0xFF, 4, lua, 1, 0, 'x'})
	f.Add([]byte{4, lua, 1, 0, 'x'})
	f.Add([]byte{0xFE, 0xFE, 0xFE, 0xFE, 0xFE, 0xFF, 4, lua, 1, 0, 'x'})
	f.Add([]byte{0xFF, 5, userInfo, 7, 0, 0, 0, 1, chatRequest, 3, chatOpen, 5, 0, 10, chatTalk, 1, 0, 'a', 5, 0, 7, 1, 0, 'b'})
	f.Add([]byte{0xFF, 0xFF, 1, logout, 4, lua, 1, 0, 'x'})
	f.Add([]byte{0xFF, 1, ping, 1, keepAlive, 3, chatClose, 5, 0, 2, 0xFF, 0xFF})
	f.Fuzz(func(t *testing.T, script []byte) {
		if len(script) > 160 {
			t.Skip()
		}
		// Script: 0xFF is a login with the right password, 0xFE one with a wrong password,
		// any other byte n is followed by n%20 raw bytes forming one request body.
		var bodies [][]byte
		for i := 0; i < len(script); i++ {
			switch script[i] {
			case 0xFF:
				bodies = append(bodies, append([]byte{login}, wireString(managerPassword)...))
			case 0xFE:
				bodies = append(bodies, append([]byte{login}, wireString("x")...))
			default:
				n := int(script[i]) % 20
				end := min(i+1+n, len(script))
				body := append([]byte(nil), script[i+1:end]...)
				if len(body) == 0 {
					body = []byte{0}
				}
				bodies = append(bodies, body)
				i = end - 1
			}
		}

		wantLua, wantTalks, wantUsers := countManagerEffects(bodies)

		m := startManager(t)
		conn, err := m.net.Dial(m.addr, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(4 * time.Second))
		// A trailing ping is answered with a pong only by an authenticated, still open session, and
		// otherwise ends in a close. Either way every earlier request has been decoded by then.
		wire := []byte{1, 0, 0xFD}
		for _, b := range append(bodies[:len(bodies):len(bodies)], []byte{ping}) {
			wire = binary.LittleEndian.AppendUint16(wire, uint16(len(b)))
			wire = append(wire, b...)
		}
		_, _ = conn.Write(wire) // The server may close first.
		var replies []byte
		var header [2]byte
		for {
			if _, err := io.ReadFull(conn, header[:]); err != nil {
				break
			}
			payload := make([]byte, binary.LittleEndian.Uint16(header[:]))
			if _, err := io.ReadFull(conn, payload); err != nil {
				break
			}
			replies = append(replies, header[:]...)
			replies = append(replies, payload...)
			if len(payload) == 1 && payload[0] == pong {
				break
			}
		}

		// Wait for tasks of a session that closed early.
		barrier := make(chan struct{})
		if !m.q.Post(func() { close(barrier) }) {
			t.Fatal("the dispatcher refused the barrier")
		}
		select {
		case <-barrier:
		case <-time.After(4 * time.Second):
			t.Fatal("the dispatcher did not reach the barrier")
		}

		if got := int(m.lua.Load()); got != wantLua {
			t.Fatalf("Lua ran %d times, want %d for %x", got, wantLua, script)
		}
		if got := int(m.w.talks.Load()); got != wantTalks {
			t.Fatalf("chat talk reached the game %d times, want %d", got, wantTalks)
		}
		if got := int(m.w.users.Load()); got != wantUsers {
			t.Fatalf("user list read %d times, want %d", got, wantUsers)
		}
		if wantUsers == 0 && m.w.other.Load() != 0 {
			t.Fatalf("an unauthenticated session reached the game %d times", m.w.other.Load())
		}
		checkManagerFrames(t, replies, wantUsers > 0)
	})
}

func wireString(s string) []byte {
	return append(binary.LittleEndian.AppendUint16(nil, uint16(len(s))), s...)
}

// countManagerEffects is the expected authentication gate: a reduced copy of the manager state machine.
func countManagerEffects(bodies [][]byte) (luaRuns, talks, users int) {
	authed := false
	tries := 0
	for _, body := range bodies {
		r := decodeManagerRequest(body)
		if !authed {
			if tries > 3 || r.op != login {
				return
			}
		}
		if r.overrun && (r.op != login || !authed) {
			return
		}
		switch r.op {
		case login:
			switch {
			case authed:
			case r.text == managerPassword:
				authed = true
				users++
			default:
				tries++
			}
		case logout:
			return
		case lua:
			luaRuns++
		case chatTalk:
			if r.channel == 5 || r.channel == 7 {
				talks++
			}
		}
	}
	return
}

// checkManagerFrames checks the replies that were read before the session closed. A reset can cut the
// stream, so the checks only reject frames that must never exist.
func checkManagerFrames(t *testing.T, raw []byte, everAuthenticated bool) {
	t.Helper()
	var first []byte
	for len(raw) >= 2 {
		n := int(binary.LittleEndian.Uint16(raw))
		if n == 0 || len(raw) < 2+n {
			break
		}
		first = append(first, raw[2])
		raw = raw[2+n:]
	}
	for i, op := range first {
		switch {
		case i == 0 && op != hello:
			t.Fatalf("first reply is %d, want hello: %v", op, first)
		case i > 0 && op == hello:
			t.Fatalf("second hello: %v", first)
		case op < errorReply || op > chatMessage:
			t.Fatalf("reply opcode %d outside the reply space: %v", op, first)
		case i > 0 && !everAuthenticated && op != errorReply && op != failure:
			t.Fatalf("an unauthenticated session received reply %d: %v", op, first)
		}
	}
}
