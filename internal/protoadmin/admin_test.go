package protoadmin

import (
	"bytes"
	"crypto/sha1"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/adler32"
	"io"
	"math/big"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/dispatch"
	"github.com/bitebait/otz/internal/netmsg"
	"github.com/bitebait/otz/internal/server"
	"github.com/bitebait/otz/internal/server/servertest"
	"github.com/bitebait/otz/internal/textlog"
	"github.com/bitebait/otz/internal/world"
)

const testPassword = "admin-fixture-pass"

func testConfig(t *testing.T, src string) *config.Config {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.lua")
	if err := os.WriteFile(path, []byte("adminPassword = "+fmt.Sprintf("%q", testPassword)+"\n"+src), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

type adminFixture struct {
	s     *Server
	m     *server.Manager
	net   *servertest.Network
	dst   string
	log   string
	slots *slotWait
}

// slotWait is broadcast after the session map changes.
type slotWait struct {
	mu   sync.Mutex
	cond *sync.Cond
}

func newSlotWait() *slotWait {
	w := &slotWait{}
	w.cond = sync.NewCond(&w.mu)
	return w
}

func (w *slotWait) broadcast() {
	w.mu.Lock()
	w.cond.Broadcast()
	w.mu.Unlock()
}

// slotNote forwards the protocol and publishes admission and removal.
type slotNote struct {
	server.Protocol
	slots *slotWait
}

func (n slotNote) OnRecvFirstMessage(c *server.Conn, m *netmsg.NetworkMessage) {
	n.Protocol.OnRecvFirstMessage(c, m)
	n.slots.broadcast()
}

func (n slotNote) OnClose(c *server.Conn) {
	n.Protocol.OnClose(c)
	n.slots.broadcast()
}

func startAdmin(t *testing.T, src string, d Deps) adminFixture {
	t.Helper()
	if d.Config == nil {
		d.Config = config.NewHolder(testConfig(t, src))
	}
	logs := t.TempDir()
	d.Log = textlog.New(textlog.Options{LogsDir: logs + "/", Console: io.Discard, OutputLog: "output.log", ConfigLoaded: true})
	if err := d.Log.Open(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Log.Close)
	s := New(d)
	var dst string
	netw := servertest.New()
	m := server.NewManager(server.Options{
		Log: d.Log, PoisonRecv: true,
		Limits: server.Limits{LoginTries: 1, LoginTimeout: time.Minute},
		Listen: func(addr netip.AddrPort) (net.Listener, error) {
			l, err := netw.Listen(addr.Addr())
			if err == nil {
				dst = l.Addr().String()
			}
			return l, err
		},
	})
	t.Cleanup(func() {
		s.Shutdown()
		m.Stop()
		m.Wait()
	})
	ip := []netip.Addr{netip.MustParseAddr("127.0.0.1")}
	slots := newSlotWait()
	svc := s.Service()
	newProto := svc.New
	svc.New = func(c *server.Conn) server.Protocol {
		return slotNote{Protocol: newProto(c), slots: slots}
	}
	if err := m.Add(svc, 7171, ip); err != nil {
		t.Fatal(err)
	}
	if err := m.Add(server.Service{ID: 0xFD, New: func(*server.Conn) server.Protocol { return otherProtocol{} }}, 7171, ip); err != nil {
		t.Fatalf("shared port: %v", err)
	}
	if dst == "" {
		t.Fatal("no loopback listener")
	}
	return adminFixture{s: s, m: m, net: netw, dst: dst, log: logs, slots: slots}
}

// A second service proves that the first byte is routed on the shared listener.
type otherProtocol struct{}

func (otherProtocol) OnConnect(*server.Conn)                           {}
func (otherProtocol) ParsePacket(*server.Conn, *netmsg.NetworkMessage) {}
func (otherProtocol) OnClose(*server.Conn)                             {}
func (otherProtocol) OnRecvFirstMessage(c *server.Conn, _ *netmsg.NetworkMessage) {
	out := netmsg.GetOutputMessage()
	out.PutU8(0xFD)
	c.Send(out)
	c.Close()
}

type adminClient struct {
	t        *testing.T
	net      net.Conn
	key      [4]uint32
	checksum bool
}

func (f adminFixture) dialAdmin(t *testing.T) *adminClient {
	t.Helper()
	return f.dial(t, "127.0.0.1", 0xFE)
}

func (f adminFixture) dial(t *testing.T, src string, id byte) *adminClient {
	t.Helper()
	c, err := f.net.Dial(f.dst, net.ParseIP(src))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	w := &adminClient{t: t, net: c}
	w.send(id)
	return w
}

func wireText(text string) []byte {
	return append(binary.LittleEndian.AppendUint16(nil, uint16(len(text))), text...)
}

func (c *adminClient) send(op ...byte) {
	c.t.Helper()
	frame := binary.LittleEndian.AppendUint16(nil, uint16(len(op)))
	frame = append(frame, op...)
	if c.key != [4]uint32{} {
		for len(frame)%8 != 0 {
			frame = append(frame, 0x33)
		}
		netmsg.XTEAEncryptBlocks(frame, c.key)
	} else if c.checksum {
		frame = frame[2:]
	}
	if c.key != [4]uint32{} || c.checksum {
		header := binary.LittleEndian.AppendUint16(nil, uint16(4+len(frame)))
		header = binary.LittleEndian.AppendUint32(header, adler32.Checksum(frame))
		frame = append(header, frame...)
	}
	if err := c.net.SetWriteDeadline(time.Now().Add(2 * time.Second)); err != nil {
		c.t.Fatal(err)
	}
	if n, err := c.net.Write(frame); err != nil || n != len(frame) {
		c.t.Fatalf("write %d/%d: %v", n, len(frame), err)
	}
}

func (c *adminClient) read(n int) []byte {
	c.t.Helper()
	buf := make([]byte, n)
	if _, err := io.ReadFull(c.net, buf); err != nil {
		c.t.Fatalf("read %d: %v", n, err)
	}
	return buf
}

func (c *adminClient) recv() []byte {
	c.t.Helper()
	if err := c.net.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		c.t.Fatal(err)
	}
	if c.key == [4]uint32{} {
		return c.read(int(binary.LittleEndian.Uint16(c.read(2))))
	}
	first := c.read(8)
	netmsg.XTEADecryptBlocks(first, c.key)
	size := int(binary.LittleEndian.Uint16(first)) + 2
	rest := (size+7)/8*8 - len(first)
	if rest > 0 {
		tail := c.read(rest)
		netmsg.XTEADecryptBlocks(tail, c.key)
		first = append(first, tail...)
	}
	for _, pad := range first[size:] {
		if pad != 0x33 {
			c.t.Fatalf("unframed encrypted reply has bad padding: %x", first)
		}
	}
	return first[2:size]
}

func (c *adminClient) expect(want ...byte) {
	c.t.Helper()
	if got := c.recv(); !bytes.Equal(got, want) {
		c.t.Fatalf("response %x, want %x", got, want)
	}
}

func (c *adminClient) reason(op byte, want string) {
	c.t.Helper()
	c.expect(append([]byte{op}, wireText(want)...)...)
}

func (c *adminClient) eof() {
	c.t.Helper()
	if err := c.net.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		c.t.Fatal(err)
	}
	var extra [1]byte
	if n, err := c.net.Read(extra[:]); n != 0 || !errors.Is(err, io.EOF) {
		c.t.Fatalf("wanted EOF, read %d (%x), err %v", n, extra[:n], err)
	}
}

func (c *adminClient) hello(policy uint16, options uint32) {
	c.t.Helper()
	want := append([]byte{1, 1, 0, 0, 0}, wireText("OTADMIN")...)
	want = binary.LittleEndian.AppendUint16(want, policy)
	want = binary.LittleEndian.AppendUint32(want, options)
	c.expect(want...)
}

func (c *adminClient) login() {
	c.t.Helper()
	wire := fmt.Sprintf("%x", sha1.Sum([]byte(testPassword)))
	c.send(append([]byte{1}, wireText(wire)...)...)
	c.expect(4)
}

func (f adminFixture) waitForSlots(t *testing.T, want int) {
	t.Helper()
	var timedOut atomic.Bool
	// Cond.Wait cannot select. The timer broadcasts so a missed count still returns.
	timer := time.AfterFunc(servertest.FailureWait(t), func() {
		timedOut.Store(true)
		f.slots.broadcast()
	})
	t.Cleanup(func() { timer.Stop() })
	defer timer.Stop()
	f.slots.mu.Lock()
	defer f.slots.mu.Unlock()
	for {
		f.s.mu.Lock()
		n := len(f.s.sessions)
		f.s.mu.Unlock()
		if n == want {
			return
		}
		if timedOut.Load() {
			t.Fatalf("admitted sessions %d, want %d", n, want)
		}
		f.slots.cond.Wait()
	}
}

func FuzzAdminLoginPacket(f *testing.F) {
	f.Add([]byte{})
	f.Add([]byte{0})
	f.Add([]byte{1, 0})
	f.Add([]byte{0xff, 0xff, 'x'})
	f.Add(wireText("fixture"))
	f.Fuzz(func(t *testing.T, body []byte) {
		if len(body)+1+4 >= netmsg.MaxSize-16 {
			t.Skip()
		}
		a := startAdmin(t, "", Deps{})
		c := a.dialAdmin(t)
		c.hello(1, 0)
		// Keep frame decoding independent of the fuzzed login body.
		c.checksum = true
		c.send(append([]byte{apMsgLogin}, body...)...)
		if len(body) < 2 || int(binary.LittleEndian.Uint16(body)) > len(body)-2 {
			c.eof()
			log, err := os.ReadFile(filepath.Join(a.log, "output.log"))
			if err != nil || bytes.Contains(log, []byte(" panicked: ")) {
				t.Fatalf("malformed login aborted unexpectedly (log read error %v)", err)
			}
			return
		}
		if got := c.recv(); len(got) == 0 || (got[0] != apMsgLoginOK && got[0] != apMsgLoginFailed) {
			t.Fatalf("invalid login reply: %x", got)
		}
	})
}

type testQueue chan dispatch.Task

func (q testQueue) Post(task dispatch.Task) bool {
	select {
	case q <- task:
		return true
	default:
		return false
	}
}

func (q testQueue) next(t *testing.T) dispatch.Task {
	t.Helper()
	select {
	case task := <-q:
		return task
	case <-time.After(2 * time.Second):
		t.Fatal("command did not reach the game queue")
		return nil
	}
}

type testWorld struct {
	world.Status
	state    atomic.Uint32
	calls    []string
	stop     func()
	pay      chan func(error)
	denyOpen bool
}

func (w *testWorld) State() world.GameState { return world.GameState(w.state.Load()) }
func (w *testWorld) record(call string)     { w.calls = append(w.calls, call) }
func (w *testWorld) SetGameStateNow(state world.GameState) bool {
	w.record(fmt.Sprintf("state:%d", state))
	if w.denyOpen && state == world.GAMESTATE_NORMAL {
		return false
	}
	w.state.Store(uint32(state))
	if state == world.GAMESTATE_SHUTDOWN && w.stop != nil {
		w.stop()
	}
	return true
}
func (w *testWorld) AdminBroadcast(text string) { w.record("broadcast:" + text) }
func (w *testWorld) SaveServerNow(shallow bool) { w.record(fmt.Sprintf("save:%t", shallow)) }
func (w *testWorld) AdminPayHousesAsync(done func(error)) {
	w.record("pay")
	if w.pay == nil {
		done(nil)
	} else {
		w.pay <- done
	}
}
func (w *testWorld) AdminReload(kind int8) { w.record(fmt.Sprintf("reload:%d", kind)) }
func (w *testWorld) AdminKick(name string) bool {
	w.record("kick:" + name)
	return name == "Online"
}
func (w *testWorld) AdminSendMail(xml string) (bool, bool) {
	w.record("mail:" + xml)
	return strings.HasPrefix(xml, "<mail"), xml == "<mail/>"
}

func TestAdmin_ClearsAuthentication(t *testing.T) {
	f := startAdmin(t, "adminLogs = true", Deps{})
	other := f.dial(t, "127.0.0.1", 0xFD)
	other.expect(0xFD)
	other.eof()
	c := f.dialAdmin(t)
	c.hello(1, 0)
	c.send(3, 1)
	c.reason(3, "cannot get public key")
	c.login()
	c.send(2, 1)
	c.reason(9, "cannot set encryption")
	c.send(6)
	c.send(5)
	c.expect(10)
	c.send(0xFF)
	c.reason(12, "not known command byte")
	c.send(4, 0xFF)
	c.reason(7, "not known server command")
	c.send(1)
	c.reason(5, "cannot login")

	reloaded := "reload-fixture"
	f.s.d.Config.Store(testConfig(t, "adminLogs = true\nadminPassword = \""+reloaded+"\"\nencryptionType = 'plain'\nadminConnectionsLimit = 2"))
	plain := f.dialAdmin(t)
	plain.hello(1, 0)
	for i := 0; i < 4; i++ {
		plain.send(append([]byte{1}, wireText("wrong-fixture-pass")...)...)
		plain.reason(5, "wrong password")
	}
	plain.send(append([]byte{1}, wireText(reloaded)...)...)
	plain.reason(12, "too many login tries")
	plain.eof()
	f.waitForSlots(t, 1)
	ok := f.dialAdmin(t)
	ok.hello(1, 0)
	ok.send(append([]byte{1}, wireText(reloaded)...)...)
	ok.expect(4)
	log, err := os.ReadFile(filepath.Join(f.log, "admin.log"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(log, []byte("ADMIN 127.0.0.1: login failed")) {
		t.Fatal("admin authentication failure missing from log")
	}
	for _, secret := range []string{testPassword, reloaded, "wrong-fixture-pass"} {
		if bytes.Contains(log, []byte(secret)) {
			t.Fatal("credential leaked in admin.log")
		}
	}
}

func TestAdmin_AdmissionAndSlots(t *testing.T) {
	for _, tc := range []struct{ name, cfg string }{
		{"disabled", "adminPassword = ''\nadminRequireLogin = false"},
		{"zero", "adminConnectionsLimit = 0"},
		{"negative", "adminConnectionsLimit = -1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := startAdmin(t, tc.cfg, Deps{})
			f.dialAdmin(t).eof()
		})
	}

	f := startAdmin(t, "", Deps{})
	f.dial(t, "127.0.0.2", 0xFE).eof()
	first := f.dialAdmin(t)
	first.hello(1, 0)
	for i := 0; i < 2; i++ {
		f.dialAdmin(t).eof()
	}
	f.waitForSlots(t, 1)
	_ = first.net.Close()
	f.waitForSlots(t, 0)
	f.s.d.Config.Store(testConfig(t, "adminLocalhostOnly = false\nadminRequireLogin = false"))
	const aliasIP = 0x0200007f
	for i := 0; i < 2; i++ {
		f.m.AddAttempt(aliasIP, 0xFD, false)
	}
	f.dial(t, "127.0.0.2", 0xFE).eof()
	for i := 0; i < 2; i++ {
		f.m.AddAttempt(aliasIP, 0xFE, false)
	}
	c := f.dial(t, "127.0.0.2", 0xFE)
	c.hello(0, 0)
	c.send(5)
	c.expect(10)
	c.send(5)
	c.expect(10)
}

func TestAdmin_RSAAndXTEA(t *testing.T) {
	// The public r3777 fixture has an embedded zero in its modulus.
	wantPub := netmsg.DefaultRSA().PublicKey()
	path := filepath.Join(t.TempDir(), "admin.key")
	keyFile := strings.Join([]string{netmsg.DefaultRSAP, netmsg.DefaultRSAQ, netmsg.DefaultRSAD}, "\n")
	if err := os.WriteFile(path, []byte(keyFile), 0o600); err != nil {
		t.Fatal(err)
	}
	encryption := "adminEncryption = 'RsA1024XtEa'\n"
	pathConfig := fmt.Sprintf("adminEncryptionData = %q", path)
	var clock atomic.Int64
	now := func() time.Time { return time.Unix(clock.Load(), 0) }
	f := startAdmin(t, encryption+pathConfig+"\nadminConnectionsLimit = 3", Deps{Now: now})
	other := startAdmin(t, "adminEncryption = 'unknown'\n"+pathConfig, Deps{})
	other.dialAdmin(t).hello(1, 0)
	if err := os.WriteFile(path+".invalid", []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"missing", "invalid"} {
		t.Run(key, func(t *testing.T) {
			unusable := startAdmin(t, encryption+fmt.Sprintf("adminEncryptionData = %q", path+"."+key), Deps{})
			plain := unusable.dialAdmin(t)
			plain.hello(3, 1)
			plain.send(5)
			plain.reason(12, "encryption needed")
			plain.eof()
			unusable.waitForSlots(t, 0)

			handshake := unusable.dialAdmin(t)
			handshake.hello(3, 1)
			handshake.send(3, 1)
			handshake.reason(3, "cannot get public key")
			handshake.send(2, 1)
			handshake.reason(9, "cannot set encryption")
		})
	}

	bad := f.dialAdmin(t)
	bad.hello(3, 1)
	bad.send(5)
	bad.reason(12, "encryption needed")
	bad.eof()
	c := f.dialAdmin(t)
	c.hello(3, 1)
	c.send(3, 2)
	c.expect(3)
	c.send(2, 2)
	c.reason(9, "no valid key type")
	c.send(2, 1, 1)
	c.reason(9, "wrong encrypted packet")
	c.send(3, 1)
	exchange := c.recv()
	if len(exchange) != 130 || exchange[0] != 2 || exchange[1] != 1 || !bytes.Equal(exchange[2:], wantPub[:]) {
		t.Fatalf("unexpected public key frame: %x", exchange)
	}
	xtea := [4]uint32{0x01020304, 0x05060708, 0xA1B2C3D4, 0x05006007}
	block := make([]byte, 128)
	for i, k := range xtea {
		binary.LittleEndian.PutUint32(block[1+4*i:], k)
	}
	modulus := new(big.Int).SetBytes(exchange[2:])
	cipher := new(big.Int).Exp(new(big.Int).SetBytes(block), big.NewInt(65537), modulus)
	clock.Store(30000)
	c.send(append([]byte{2, 1}, cipher.FillBytes(block)...)...)
	c.key = xtea
	c.expect(8)
	c.login()
	c.send(5)
	c.expect(10)
	_ = c.net.Close()
	f.waitForSlots(t, 0)

	late := f.dialAdmin(t)
	late.hello(3, 1)
	clock.Store(60001)
	late.send(3, 1)
	late.eof()

	f.s.Shutdown()
	held, stopped := f.s.security()
	if held != nil || !stopped {
		t.Fatal("shutdown retained the RSA key")
	}

	if err := os.WriteFile(path, []byte("1\n2\n3\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	invalid := startAdmin(t, encryption+pathConfig, Deps{})
	rejected := invalid.dialAdmin(t)
	rejected.hello(3, 1)
	rejected.send(3, 1)
	rejected.reason(3, "cannot get public key")
	rejected.send(2, 1)
	rejected.reason(9, "cannot set encryption")
	wire := fmt.Sprintf("%x", sha1.Sum([]byte(testPassword)))
	rejected.send(append([]byte{1}, wireText(wire)...)...)
	rejected.reason(12, "encryption needed")
	rejected.eof()
	log, err := os.ReadFile(filepath.Join(invalid.log, "output.log"))
	if err != nil || !bytes.Contains(log, []byte("Unable to set RSA1024XTEA key!")) {
		t.Fatalf("invalid RSA warning missing (read error %v)", err)
	}
}

func TestAdmin_LoginDeadlineAndCommandGate(t *testing.T) {
	var clock atomic.Int64
	q := make(testQueue, 1)
	f := startAdmin(t, "adminConnectionsLimit = 2", Deps{
		Now: func() time.Time { return time.Unix(clock.Load(), 0) }, Queue: q, World: &testWorld{},
	})
	c := f.dialAdmin(t)
	c.hello(1, 0)
	c.send(4, 2)
	c.send(4, 2)
	c.reason(12, "you are not logged in")
	c.eof()
	if len(q) != 0 {
		t.Fatal("command queued before login")
	}
	late := f.dialAdmin(t)
	late.hello(1, 0)
	clock.Store(30000)
	late.send(append([]byte{1}, wireText("wrong")...)...)
	late.reason(5, "wrong password")
	clock.Add(1)
	late.send(append([]byte{1}, wireText("wrong")...)...)
	late.eof()
}

func TestAdmin_CommandQueue(t *testing.T) {
	q := make(testQueue, 1)
	w := &testWorld{}
	f := startAdmin(t, "", Deps{Queue: q, World: w, Status: w})
	c := f.dialAdmin(t)
	c.hello(1, 0)
	c.login()

	cases := []struct {
		wire   []byte
		early  bool
		effect string
		fail   string
	}{
		{append([]byte{1}, wireText("message")...), true, "broadcast:message", ""},
		{[]byte{2}, true, "state:5", ""},
		{[]byte{3}, false, "pay", ""},
		{[]byte{4}, false, "state:3", ""},
		{[]byte{6, 255}, false, "reload:-1", ""},
		{append([]byte{9}, wireText("Online")...), false, "kick:Online", ""},
		{append([]byte{9}, wireText("Offline")...), false, "kick:Offline", "player is not online"},
		{[]byte{13}, true, "save:false", ""},
		{append([]byte{14}, wireText("<mail/>")...), false, "mail:<mail/>", ""},
		{append([]byte{14}, wireText("broken")...), false, "mail:broken", "could not parse the box"},
		{append([]byte{14}, wireText("<mail to='offline'/>")...), false, "mail:<mail to='offline'/>", "could not send the box"},
		{[]byte{15}, true, "save:true", ""},
	}
	for _, tc := range cases {
		c.send(append([]byte{4}, tc.wire...)...)
		task := q.next(t)
		if tc.early {
			c.expect(6)
		}
		// Reuse the receive buffer before the task reads its arguments. The ping must
		// return before the command effect, even when the command reply is deferred.
		c.send(5)
		c.expect(10)
		task()
		if !tc.early {
			if tc.fail == "" {
				c.expect(6)
			} else {
				c.reason(7, tc.fail)
			}
		}
		if len(w.calls) == 0 || w.calls[len(w.calls)-1] != tc.effect {
			t.Fatalf("command %d recorded %v, want last effect %q", tc.wire[0], w.calls, tc.effect)
		}
	}
	if len(w.calls) != len(cases) {
		t.Fatalf("commands executed more than once: %v", w.calls)
	}

	c.send(4, 5)
	task := q.next(t)
	w.stop = f.m.Stop
	done := make(chan struct{})
	go func() {
		defer close(done)
		task()
	}()
	c.expect(6)
	c.eof()
	<-done
	if w.State() != world.GAMESTATE_SHUTDOWN {
		t.Fatal("shutdown task did not take effect")
	}
	if !slices.Equal(w.calls[len(cases):], []string{"state:7"}) {
		t.Fatalf("unexpected shutdown effects: %v", w.calls[len(cases):])
	}
}

func TestAdmin_DeadCallbacksAndRejectedPost(t *testing.T) {
	w := &testWorld{}
	q := make(testQueue, 1)
	f := startAdmin(t, "", Deps{Queue: q, World: w, Status: w})
	for _, cmd := range [][]byte{
		{6, 1}, append([]byte{9}, wireText("Online")...), append([]byte{14}, wireText("<mail/>")...),
	} {
		c := f.dialAdmin(t)
		c.hello(1, 0)
		c.login()
		c.send(append([]byte{4}, cmd...)...)
		task := q.next(t)
		_ = c.net.Close()
		f.waitForSlots(t, 0)
		task()
	}
	if len(w.calls) != 0 {
		t.Fatalf("dead sessions changed world: %v", w.calls)
	}

	q <- func() {} // Reject the next Post.
	rejected := f.dialAdmin(t)
	rejected.hello(1, 0)
	rejected.login()
	rejected.send(4, 13)
	rejected.eof()
	f.waitForSlots(t, 0)
	q.next(t)()
	if len(w.calls) != 0 {
		t.Fatalf("rejected commands changed world: %v", w.calls)
	}

	stopped := f.dialAdmin(t)
	stopped.hello(1, 0)
	stopped.login()
	stopped.send(4, 3)
	pay := q.next(t)
	f.s.Shutdown()
	stopped.eof()
	pay()
	if !slices.Equal(w.calls, []string{"pay"}) {
		t.Fatalf("accepted rent command lost on disconnect: %v", w.calls)
	}
	f.dialAdmin(t).eof()
}

func TestAdmin_PayHousesCompletesAfterWorldResult(t *testing.T) {
	q := make(testQueue, 1)
	w := &testWorld{pay: make(chan func(error), 1)}
	f := startAdmin(t, "", Deps{Queue: q, World: w, Status: w})
	c := f.dialAdmin(t)
	c.hello(1, 0)
	c.login()
	for _, err := range []error{nil, errors.New("rent rolled back")} {
		c.send(4, 3)
		q.next(t)()
		done := <-w.pay
		c.send(5)
		c.expect(10)
		done(err)
		if err == nil {
			c.expect(6)
		} else {
			c.reason(7, "pay houses failed")
		}
	}
}

func TestAdmin_OpenServerReportsRefusedState(t *testing.T) {
	q := make(testQueue, 1)
	w := &testWorld{denyOpen: true}
	w.state.Store(uint32(world.GAMESTATE_CLOSING))
	f := startAdmin(t, "", Deps{Queue: q, World: w, Status: w})
	c := f.dialAdmin(t)
	c.hello(1, 0)
	c.login()
	c.send(4, 4)
	q.next(t)()
	c.reason(7, "could not open server")
	if w.State() != world.GAMESTATE_CLOSING {
		t.Fatal("refused command opened the server")
	}
}

func TestAdmin_GameShutdownAndOptionalLogin(t *testing.T) {
	w := &testWorld{}
	q := make(testQueue, 1)
	f := startAdmin(t, "adminRequireLogin = false\nadminConnectionsLimit = 2", Deps{
		Queue: q, World: w, Status: w,
	})
	c := f.dialAdmin(t)
	c.hello(0, 0)
	c.send(4, 2) // The first message only advances past negotiation.
	c.send(5)
	c.expect(10)
	if len(q) != 0 {
		t.Fatal("command executed during the negotiation transition")
	}
	c.send(4, 13)
	c.expect(6)
	q.next(t)()
	if !slices.Equal(w.calls, []string{"save:false"}) {
		t.Fatalf("optional login effects: %v", w.calls)
	}

	w.state.Store(uint32(world.GAMESTATE_SHUTDOWN))
	c.send(5)
	c.eof()
	f.dialAdmin(t).eof()
}

// checkAdminNoPanic fails when the transport logged a recovered panic from a protocol callback.
func checkAdminNoPanic(t *testing.T, f adminFixture) {
	t.Helper()
	log, err := os.ReadFile(filepath.Join(f.log, "output.log"))
	if err == nil && bytes.Contains(log, []byte(" panicked: ")) {
		t.Fatalf("admin handler panicked:\n%s", log)
	}
}

func adminLoginWire() []byte {
	return append([]byte{apMsgLogin}, wireText(fmt.Sprintf("%x", sha1.Sum([]byte(testPassword))))...)
}

// FuzzAdminCommand sends one command to a logged-in or anonymous session. The command arguments
// may be truncated, which must close the session without reaching the game queue.
func FuzzAdminCommand(f *testing.F) {
	for _, op := range []uint8{cmdBroadcast, cmdCloseServer, cmdPayHouses, cmdOpenServer, cmdShutdown, cmdReload,
		cmdKick, cmdSave, cmdSendMail, cmdShallowSave, 0, 7, 255} {
		f.Add(op, "message", int8(-1), false, true)
	}
	f.Add(cmdKick, "Online", int8(0), false, true)
	f.Add(cmdSendMail, "<mail/>", int8(0), false, true)
	f.Add(cmdSendMail, "<mail to='offline'/>", int8(0), false, true)
	f.Add(cmdBroadcast, "", int8(0), true, true)
	f.Add(cmdReload, "", int8(5), true, true)
	f.Add(cmdBroadcast, "x", int8(0), false, false)
	f.Fuzz(func(t *testing.T, op uint8, text string, reload int8, truncate, loggedIn bool) {
		if len(text) > 2048 {
			t.Skip()
		}
		q := make(testQueue, 4)
		w := &testWorld{}
		fx := startAdmin(t, "", Deps{Queue: q, World: w, Status: w})
		c := fx.dialAdmin(t)
		c.hello(1, 0)

		var args []byte
		switch op {
		case cmdBroadcast, cmdKick, cmdSendMail:
			args = wireText(text)
		case cmdReload:
			args = []byte{byte(reload)}
		}
		cut := truncate && len(args) > 0
		if cut {
			args = args[:len(args)-1]
		}
		if loggedIn {
			c.login()
		}
		command := append([]byte{apMsgCommand, op}, args...)
		c.send(command...)
		if !loggedIn {
			// The original advances one state per packet: the first command only leaves the handshake state.
			c.send(command...)
		}

		var effects []string
		switch {
		case !loggedIn:
			c.reason(apMsgError, "you are not logged in")
			c.eof()
		case cut:
			c.eof()
		default:
			effects = runAdminCommand(t, c, q, w, op, text, reload)
		}
		if len(q) != 0 {
			t.Fatalf("%d tasks left on the game queue", len(q))
		}
		if fmt.Sprint(w.calls) != fmt.Sprint(effects) {
			t.Fatalf("world calls %q, want %q", w.calls, effects)
		}
		checkAdminNoPanic(t, fx)
	})
}

// runAdminCommand checks the replies of one well-formed command and returns the world calls it must cause.
func runAdminCommand(t *testing.T, c *adminClient, q testQueue, w *testWorld, op uint8, text string, reload int8) []string {
	t.Helper()
	var effects []string
	alive := true
	switch op {
	case cmdBroadcast:
		c.expect(apMsgCommandOK)
		q.next(t)()
		effects = []string{"broadcast:" + text}
	case cmdCloseServer:
		c.expect(apMsgCommandOK)
		q.next(t)()
		effects = []string{fmt.Sprintf("state:%d", world.GAMESTATE_CLOSED)}
	case cmdSave, cmdShallowSave:
		c.expect(apMsgCommandOK)
		q.next(t)()
		effects = []string{fmt.Sprintf("save:%t", op == cmdShallowSave)}
	case cmdShutdown:
		// The queued task waits for the acknowledgement before it stops the game.
		c.expect(apMsgCommandOK)
		q.next(t)()
		effects = []string{fmt.Sprintf("state:%d", world.GAMESTATE_SHUTDOWN)}
		c.eof()
		alive = false
	case cmdPayHouses:
		q.next(t)()
		c.expect(apMsgCommandOK)
		effects = []string{"pay"}
	case cmdOpenServer:
		q.next(t)()
		c.expect(apMsgCommandOK)
		effects = []string{fmt.Sprintf("state:%d", world.GAMESTATE_NORMAL)}
	case cmdReload:
		q.next(t)()
		c.expect(apMsgCommandOK)
		effects = []string{fmt.Sprintf("reload:%d", reload)}
	case cmdKick:
		q.next(t)()
		if text == "Online" {
			c.expect(apMsgCommandOK)
		} else {
			c.reason(apMsgCommandFailed, "player is not online")
		}
		effects = []string{"kick:" + text}
	case cmdSendMail:
		q.next(t)()
		switch {
		case !strings.HasPrefix(text, "<mail"):
			c.reason(apMsgCommandFailed, "could not parse the box")
		case text != "<mail/>":
			c.reason(apMsgCommandFailed, "could not send the box")
		default:
			c.expect(apMsgCommandOK)
		}
		effects = []string{"mail:" + text}
	default:
		c.reason(apMsgCommandFailed, "not known server command")
	}
	if alive {
		c.send(apMsgPing)
		c.expect(apMsgPingOK)
	}
	return effects
}

// badAdminRSABlock is a ciphertext whose plaintext does not start with a zero byte, so the server must
// refuse it as an encryption request. FuzzAdminSessionSequence checks that assumption at start-up.
var badAdminRSABlock = bytes.Repeat([]byte{0xFF}, netmsg.RSABlockSize)

// FuzzAdminSessionSequence replays an arbitrary packet sequence against the handshake and login
// state machine and checks the authentication gates on the replies the server sent.
func FuzzAdminSessionSequence(f *testing.F) {
	probe := bytes.Clone(badAdminRSABlock)
	if netmsg.DefaultRSA().Decrypt(probe) != nil || probe[0] == 0 {
		f.Fatal("badAdminRSABlock decrypts to a valid plaintext")
	}
	f.Add(true, false, false, []byte{2, 4, 0})
	f.Add(true, false, false, []byte{4, 2})
	f.Add(true, false, false, []byte{3, 3, 3, 3, 3, 2})
	f.Add(false, false, false, []byte{4, 0, 1})
	f.Add(true, true, false, []byte{5, 6, 2, 4})
	f.Add(true, true, false, []byte{2})
	f.Add(true, false, true, []byte{2, 4})
	f.Add(false, true, true, []byte{0, 7, 9, 7, 200})
	f.Fuzz(func(t *testing.T, needLogin, needEncryption, late bool, script []byte) {
		if len(script) > 40 {
			t.Skip()
		}
		src := fmt.Sprintf("adminRequireLogin = %t\nadminLogs = true\n", needLogin)
		policy, options := uint16(0), uint32(0)
		if needLogin {
			policy |= requireLogin
		}
		if needEncryption {
			path := filepath.Join(t.TempDir(), "admin.key")
			key := strings.Join([]string{netmsg.DefaultRSAP, netmsg.DefaultRSAQ, netmsg.DefaultRSAD}, "\n")
			if err := os.WriteFile(path, []byte(key), 0o600); err != nil {
				t.Fatal(err)
			}
			src += fmt.Sprintf("adminEncryption = 'RsA1024XtEa'\nadminEncryptionData = %q\n", path)
			policy |= requireEncryption
			options |= supportsRSA
		}
		var clock atomic.Int64
		clock.Store(1000)
		now := func() time.Time { return time.Unix(clock.Load(), 0) }
		q := make(testQueue, 64)
		w := &testWorld{}
		fx := startAdmin(t, src, Deps{Queue: q, World: w, Status: w, Now: now})
		c := fx.dialAdmin(t)
		c.hello(policy, options)
		var wantTimeout string
		if late {
			switch {
			case needEncryption:
				wantTimeout = "encryption timeout"
			case needLogin:
				// The first packet advances past the disabled encryption gate.
				c.send(apMsgPing)
				c.expect(apMsgPingOK)
				wantTimeout = "login timeout"
			}
			clock.Store(1000 + handshakeSeconds + 1)
		}

		var wire []byte
		frame := func(op ...byte) {
			wire = append(wire, binary.LittleEndian.AppendUint16(nil, uint16(len(op)))...)
			wire = append(wire, op...)
		}
		for i := 0; i < len(script); i++ {
			switch script[i] % 8 {
			case 0:
				frame(apMsgPing)
			case 1:
				frame(apMsgKeepAlive)
			case 2:
				frame(adminLoginWire()...)
			case 3:
				frame(append([]byte{apMsgLogin}, wireText("wrong")...)...)
			case 4:
				frame(append([]byte{apMsgCommand, cmdBroadcast}, wireText("m")...)...)
			case 5:
				frame(apMsgKeyExchange, 1)
			case 6:
				frame(append([]byte{apMsgEncryption, 1}, badAdminRSABlock...)...)
			case 7:
				op := byte(0xFE)
				if i+1 < len(script) {
					i++
					op = 7 + script[i]%200
				}
				frame(op)
			}
		}
		if wantTimeout != "" && len(wire) > 0 {
			firstLen := int(binary.LittleEndian.Uint16(wire))
			c.send(wire[2 : 2+firstLen]...)
			c.eof()
			log, err := os.ReadFile(filepath.Join(fx.log, "admin.log"))
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Contains(log, []byte(wantTimeout)) {
				t.Fatalf("expired handshake did not log %q", wantTimeout)
			}
		} else {
			_ = c.net.SetDeadline(time.Now().Add(3 * time.Second))
			_, _ = c.net.Write(wire) // The server may close first; only the replies matter.
			if w, ok := c.net.(interface{ CloseWrite() error }); ok {
				_ = w.CloseWrite()
			}
			raw, _ := io.ReadAll(c.net) // A reset after the server closes still returns the replies read so far.
			checkAdminReplies(t, raw, needLogin, needEncryption)
		}
		fx.waitForSlots(t, 0)
		checkAdminNoPanic(t, fx)
	})
}

// checkAdminReplies parses the server's plaintext frames and checks the authentication gates.
// Frames cut off by a reset are ignored, so every check is a safety property of what was seen.
func checkAdminReplies(t *testing.T, raw []byte, needLogin, needEncryption bool) {
	t.Helper()
	var ops []byte
	for len(raw) >= 2 {
		n := int(binary.LittleEndian.Uint16(raw))
		if n == 0 || len(raw) < 2+n {
			break
		}
		ops = append(ops, raw[2])
		raw = raw[2+n:]
	}
	loggedIn, encrypted, failedLogins := false, false, 0
	for i, op := range ops {
		switch {
		case op == apMsgHello:
			t.Fatalf("second hello at position %d of %v", i, ops)
		case op == apMsgMessage || op > apMsgError:
			t.Fatalf("unexpected reply opcode %d in %v", op, ops)
		case op == apMsgLoginOK:
			if needEncryption && !encrypted {
				t.Fatalf("login accepted without encryption: %v", ops)
			}
			loggedIn = true
		case op == apMsgEncryptionOK:
			encrypted = true
		case op == apMsgLoginFailed && needLogin && !loggedIn:
			failedLogins++
		case (op == apMsgCommandOK || op == apMsgCommandFailed) && needLogin && !loggedIn:
			t.Fatalf("command reply before login: %v", ops)
		case (op == apMsgCommandOK || op == apMsgCommandFailed) && needEncryption && !encrypted:
			t.Fatalf("command reply before encryption: %v", ops)
		}
	}
	if failedLogins > 4 {
		t.Fatalf("%d failed logins were answered, the limit is 4: %v", failedLogins, ops)
	}
}
