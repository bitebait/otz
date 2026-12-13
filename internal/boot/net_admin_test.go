// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"bytes"
	"database/sql"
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
	"reflect"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/netmsg"
	"github.com/bitebait/otz/internal/testclient"
	"github.com/bitebait/otz/internal/world"
)

const adminTestPassword = "admin-fixture-password"

func adminLoopbackAddr(port int) string {
	return net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
}

func startAdminProtocolServer(t *testing.T, env *testEnv) (*Server, func()) {
	t.Helper()
	s, done := startRun(t, env)
	wait := sync.OnceFunc(func() {
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(5 * time.Second):
			t.Error("Run did not return after the close")
		}
	})
	t.Cleanup(func() {
		s.Close()
		wait()
	})
	return s, wait
}

// Send a plaintext admin frame before switching to the asymmetric XTEA framing.
type adminProtocolClient struct {
	t         *testing.T
	c         net.Conn
	key       [4]uint32
	encrypted bool
}

func dialAdminProtocol(t *testing.T, port int) *adminProtocolClient {
	t.Helper()
	c, err := net.DialTimeout("tcp4", adminLoopbackAddr(port), 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	w := &adminProtocolClient{t: t, c: c}
	w.send(0xFE)
	return w
}

func (w *adminProtocolClient) send(body ...byte) {
	w.t.Helper()
	frame := binary.LittleEndian.AppendUint16(nil, uint16(len(body)))
	frame = append(frame, body...)
	if w.encrypted {
		for len(frame)%8 != 0 {
			frame = append(frame, 0x33)
		}
		netmsg.XTEAEncryptBlocks(frame, w.key)
		header := binary.LittleEndian.AppendUint16(nil, uint16(4+len(frame)))
		header = binary.LittleEndian.AppendUint32(header, adler32.Checksum(frame))
		frame = append(header, frame...)
	}
	if err := w.c.SetWriteDeadline(time.Now().Add(3 * time.Second)); err != nil {
		w.t.Fatal(err)
	}
	if n, err := w.c.Write(frame); err != nil || n != len(frame) {
		w.t.Fatalf("write Admin: %d/%d, %v", n, len(frame), err)
	}
}

func (w *adminProtocolClient) read(n int) []byte {
	w.t.Helper()
	out := make([]byte, n)
	if _, err := io.ReadFull(w.c, out); err != nil {
		w.t.Fatalf("read Admin (%d bytes): %v", n, err)
	}
	return out
}

func (w *adminProtocolClient) recv() []byte {
	w.t.Helper()
	if err := w.c.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		w.t.Fatal(err)
	}
	if w.encrypted {
		// ENCRYPTION_OK, LOGIN_OK and PING_OK each fit one block without an outer header.
		block := w.read(8)
		netmsg.XTEADecryptBlocks(block, w.key)
		if n := binary.LittleEndian.Uint16(block); n != 1 || !bytes.Equal(block[3:], []byte{0x33, 0x33, 0x33, 0x33, 0x33}) {
			w.t.Fatalf("block XTEA of the output Admin: %x", block)
		}
		return block[2:3]
	}
	size := binary.LittleEndian.Uint16(w.read(2))
	if size == 0 || size > netmsg.MaxSize {
		w.t.Fatalf("size of frame Admin: %d", size)
	}
	return w.read(int(size))
}

func (w *adminProtocolClient) expect(want ...byte) {
	w.t.Helper()
	if got := w.recv(); !bytes.Equal(got, want) {
		w.t.Fatalf("frame Admin = %x, expected %x", got, want)
	}
}

func (w *adminProtocolClient) eof() {
	w.t.Helper()
	if err := w.c.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		w.t.Fatal(err)
	}
	var b [1]byte
	if n, err := w.c.Read(b[:]); n != 0 || !errors.Is(err, io.EOF) {
		w.t.Fatalf("expected EOF without data Admin: %d %x %v", n, b[:n], err)
	}
}

func appendAdminProtocolString(prefix []byte, value string) []byte {
	return append(binary.LittleEndian.AppendUint16(prefix, uint16(len(value))), value...)
}

func (w *adminProtocolClient) hello(policy uint16, options uint32) {
	w.t.Helper()
	frame := appendAdminProtocolString([]byte{1, 1, 0, 0, 0}, "OTADMIN")
	frame = binary.LittleEndian.AppendUint16(frame, policy)
	w.expect(binary.LittleEndian.AppendUint32(frame, options)...)
}

func (w *adminProtocolClient) loginAndPing() {
	w.t.Helper()
	w.send(appendAdminProtocolString([]byte{1}, adminTestPassword)...)
	w.expect(4)
	w.send(5)
	w.expect(10)
}

func TestCleartextAdminCommandsOnSharedPort(t *testing.T) {
	env := newReservedEnv(t, "accountManager=false\nadminPort=0\nadminPassword='"+adminTestPassword+"'\nmanagerPassword='manager-fixture-password'\n")
	port := env.ports[0]
	args := []string{"--admin-port=" + strconv.Itoa(port+(1<<16))}
	ov, ok := ParseArgs(args, io.Discard)
	if !ok || ov.AdminPort == 0 {
		t.Fatal("ParseArgs did not preserve --admin-port")
	}
	env.opts.Overrides.AdminPort = ov.AdminPort
	// The override matches Login only after conversion to u16.
	appendAdminProtocolConfig(t, env, fmt.Sprintf("\nmanagerPort=%d\n", port))
	d, err := sql.Open("sqlite", env.dbFile)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	seedAlice(t, d)

	s, _ := startAdminProtocolServer(t, env)
	a := dialAdminProtocol(t, port)
	a.hello(1, 0)
	a.loginAndPing()

	m, err := testclient.DialManager(adminLoopbackAddr(port), 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.Close() })
	wantManager := appendAdminProtocolString([]byte{4, 1, 0, 0, 0}, "TFMANAGER")
	if got, err := m.Recv(); err != nil || !bytes.Equal(got, wantManager) {
		t.Fatalf("shared HELLO Manager = %x, %v", got, err)
	}
	reply, err := testclient.Login(adminLoopbackAddr(port), testclient.LoginParams{
		Account: "tester", Password: "pw", Version: 860, Timeout: 3 * time.Second,
	})
	if err != nil || reply.Refusal != nil || len(reply.Chars) != 1 || reply.Chars[0].Name != "Alice" {
		t.Fatalf("shared 8.60 login: %+v, %v", reply, err)
	}
	alice := dialAlice(t, s, env.ports[1])

	const message = "admin broadcast"
	a.send(appendAdminProtocolString([]byte{4, 1}, message)...)
	a.expect(6)
	if _, err := alice.Wait(matchesGameText(enums.MSG_STATUS_WARNING, message), 3*time.Second); err != nil {
		t.Fatalf("broadcast did not arrive at the client 8.60: %v", err)
	}
	a.send(appendAdminProtocolString([]byte{4, 9}, "Ali~")...)
	a.expect(6)
	removedClosed(t, alice, false)
	if found := removedOnQueue(t, s, func() bool { return s.Game.PlayerByName("Alice") != nil }); found {
		t.Fatal("kick deixou Alice online")
	}

	a.send(appendAdminProtocolString([]byte{4, 14}, `<mail to="Alice"/>`)...)
	a.expect(6)
	var parcels int
	err = d.QueryRow("SELECT COUNT(*) FROM player_depotitems WHERE player_id=11 AND itemtype=?", enums.ITEM_PARCEL_STAMPED).Scan(&parcels)
	if err != nil || parcels != 1 {
		t.Fatalf("SEND_MAIL in the offline depot of Alice: %d parcels, %v", parcels, err)
	}
}

func TestAdminRSAAndConnectionCleanupOnShutdown(t *testing.T) {
	ref := refRoot(t)
	env := newReservedEnv(t, "adminEncryption='RSA1024XTEA'\nadminEncryptionData='admin.key'\nadminConnectionsLimit=2\nadminPassword='"+adminTestPassword+"'\n")
	port := env.ports[3]
	appendAdminProtocolConfig(t, env, fmt.Sprintf("\nadminPort=%d\n", port))
	keyFile := netmsg.DefaultRSAP + "\n" + netmsg.DefaultRSAQ + "\n" + netmsg.DefaultRSAD
	if err := os.WriteFile(filepath.Join(env.dir, "admin.key"), []byte(keyFile), 0o600); err != nil {
		t.Fatal(err)
	}
	linkDatapackForLoginRevision(t, env.dir, ref)
	t.Chdir(env.dir)
	s, wait := startAdminProtocolServer(t, env)
	clients := []*adminProtocolClient{dialAdminProtocol(t, port), dialAdminProtocol(t, port)}
	for _, client := range clients {
		client.hello(3, 1)
		client.send(3, 1)
		wire := client.recv()
		pub := netmsg.DefaultRSA().PublicKey()
		if len(wire) != 130 || wire[0] != 2 || wire[1] != 1 || !bytes.Equal(wire[2:], pub[:]) {
			t.Fatalf("switch of key Admin: %x", wire)
		}
		client.key = [4]uint32{0x1020304, 0x5060708, 0x90a0b0c, 0xd0e0f10}
		block := make([]byte, 128)
		for i, word := range client.key {
			binary.LittleEndian.PutUint32(block[1+4*i:], word)
		}
		cipher := new(big.Int).Exp(new(big.Int).SetBytes(block), big.NewInt(65537), new(big.Int).SetBytes(wire[2:]))
		client.send(append([]byte{2, 1}, cipher.FillBytes(block)...)...)
		client.encrypted = true
		client.expect(8)
		client.loginAndPing()
	}

	// shutdown schedules persistence. Admin resources close in shutdownComplete,
	// which finishes before Run returns, so the read happens after wait.
	if !s.Queue.Post(func() { s.shutdown() }) {
		t.Fatal("queue refused shutdown")
	}
	for _, client := range clients {
		client.eof()
	}
	wait()
	admin := reflect.ValueOf(s.admin).Elem()
	if !admin.FieldByName("stopped").Bool() || !admin.FieldByName("key").IsNil() ||
		admin.FieldByName("sessions").Len() != 0 {
		t.Error("shutdown retained the RSA or sessions Admin")
	}
	if n := s.Services.Conns(); n != 0 {
		t.Errorf("shutdown left %d connections", n)
	}
	if got := s.Status.State(); got != world.GAMESTATE_SHUTDOWN {
		t.Errorf("final state = %d", got)
	}
}

func appendAdminProtocolConfig(t *testing.T, env *testEnv, extra string) {
	t.Helper()
	f, err := os.OpenFile(env.opts.Overrides.ConfigFile, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.WriteString(extra)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		t.Fatal(err)
	}
}

func TestAdminPortBindingAndConnectionRules(t *testing.T) {
	for _, name := range []string{"disabled", "no_password", "manager_only", "status_external_destination", "game_collision"} {
		t.Run(name, func(t *testing.T) {
			env := newReservedEnv(t, "bindOnlyGlobalAddress=true\nadminPassword='"+adminTestPassword+"'\nadminLogs=true\nadminLocalhostOnly=false\n")
			var port int
			password := adminTestPassword
			listen := env.opts.listen
			switch name {
			case "no_password":
				ports, listeners := listenTestPorts(t, 1)
				port = ports[0]
				listenAdmin := takeTestListeners(t, listeners)
				listenFixture := listen
				listen = func(addr netip.AddrPort) (net.Listener, error) {
					if int(addr.Port()) == port {
						return listenAdmin(addr)
					}
					return listenFixture(addr)
				}
				password = ""
				appendAdminProtocolConfig(t, env, "\nadminRequireLogin=false\n")
			case "manager_only":
				port = env.ports[3]
			case "status_external_destination":
				port = env.ports[2]
			case "game_collision":
				port = env.ports[1]
			}
			appendAdminProtocolConfig(t, env, fmt.Sprintf("\nadminPort=%d\nadminPassword=%q\n", port, password))
			env.opts.ForceLoopback = false
			listened := map[uint16]netip.Addr{}
			env.opts.listen = func(addr netip.AddrPort) (net.Listener, error) {
				l, err := checkedLoopbackListener(t, listen, addr)
				if err != nil {
					return nil, err
				}
				listened[addr.Port()] = addr.Addr()
				if name == "status_external_destination" && int(addr.Port()) == port {
					return externalDestinationListener{l}, nil // simulated destination, real loopback socket
				}
				return l, nil
			}
			s, _ := startAdminProtocolServer(t, env)
			if t.Failed() {
				t.FailNow()
			}
			if port == 0 {
				if got := s.Services.Ports(); len(got) != 4 {
					t.Fatalf("adminPort=0: ports %v", got)
				}
				if s.admin != nil {
					t.Fatal("adminPort=0 inicializou Admin")
				}
				dialAdminProtocol(t, env.ports[0]).eof()
				return
			}
			if !slices.Contains(s.Services.Ports(), uint16(port)) {
				t.Fatalf("port Admin %d missing", port)
			}

			want := netip.MustParseAddr("127.0.0.1")
			if name == "status_external_destination" {
				want = netip.IPv4Unspecified()
			}
			if got := listened[uint16(port)]; got != want {
				t.Fatalf("bind Admin %d in %v, expected %v", port, got, want)
			}
			a := dialAdminProtocol(t, port)
			switch name {
			case "no_password":
				a.eof()
				log, err := os.ReadFile(filepath.Join(env.dir, "logs", "admin.log"))
				if err != nil || !bytes.Contains(log, []byte("connection attempt on disabled protocol")) {
					t.Fatalf("the refusal did not come of Admin: %v", err)
				}
			case "status_external_destination":
				a.eof()
				log, err := os.ReadFile(filepath.Join(env.dir, "logs", "admin.log"))
				if err != nil || !bytes.Contains(log, []byte("forbidden connection attempt")) {
					t.Fatalf("Admin did not record the refusal by external destination: %v", err)
				}
			default:
				a.hello(1, 0)
				a.loginAndPing()
			}
			if name == "game_collision" {
				requireInOrder(t, env.out.String(), "game protocol and admin protocol cannot use the same port")
			}
		})
	}
}
