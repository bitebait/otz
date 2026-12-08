package server

import (
	"errors"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/bitebait/otz/internal/textlog"
)

type acceptRecoveryListener struct {
	accept func() (net.Conn, error)
	closed chan struct{}
	closes atomic.Int32
}

func (l *acceptRecoveryListener) Accept() (net.Conn, error) { return l.accept() }
func (l *acceptRecoveryListener) Addr() net.Addr {
	return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 7171}
}
func (l *acceptRecoveryListener) Close() error {
	// Close runs on the accept goroutine, which exits before synctest.Wait.
	if l.closes.Add(1) == 1 {
		close(l.closed)
	}
	return nil
}

type acceptRecoveryConn struct{ net.Conn }

func (acceptRecoveryConn) RemoteAddr() net.Addr {
	return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 1234}
}

func acceptExhaustedError() error {
	var err error = syscall.EMFILE
	if runtime.GOOS == "windows" {
		err = syscall.Errno(10024)
	}
	return &net.OpError{Op: "accept", Net: "tcp", Err: err}
}

func startAcceptRecoveryTest(t *testing.T, opts Options, svc Service) *Manager {
	t.Helper()
	m := NewManager(opts)
	t.Cleanup(func() { m.Stop(); m.Wait() })
	if err := m.Add(svc, 7171, []netip.Addr{ipv4Loopback}); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestAcceptRecoveryRetriesSameListener(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		conn, peer := net.Pipe()
		defer func() { _ = peer.Close() }()
		start := time.Now()
		var attempts []time.Duration
		listener := &acceptRecoveryListener{closed: make(chan struct{})}
		listener.accept = func() (net.Conn, error) {
			attempts = append(attempts, time.Since(start))
			switch len(attempts) {
			case 1, 2, 3, 5:
				return nil, acceptExhaustedError()
			case 4:
				return acceptRecoveryConn{conn}, nil
			}
			<-listener.closed
			return nil, net.ErrClosed
		}

		admitted := make(chan struct{}, 1)
		svc := Service{SingleSocket: true, Name: "accept recovery", New: func(*Conn) Protocol {
			admitted <- struct{}{}
			return nil
		}}
		dir := t.TempDir()
		log := textlog.New(textlog.Options{LogsDir: dir + string(os.PathSeparator), Console: io.Discard})
		t.Cleanup(log.Close)
		if err := log.Open(); err != nil {
			t.Fatal(err)
		}
		listens := 0
		startAcceptRecoveryTest(t, Options{Log: log, Listen: func(netip.AddrPort) (net.Listener, error) {
			listens++
			return listener, nil
		}}, svc)

		time.Sleep(40 * time.Millisecond)
		synctest.Wait()
		select {
		case <-admitted:
		default:
			t.Fatal("connection was not admitted after the transient errors")
		}
		want := []time.Duration{0, 5, 15, 35, 35, 40}
		for i := range want {
			want[i] *= time.Millisecond
		}
		if listens != 1 || listener.closes.Load() != 0 || !slices.Equal(attempts, want) {
			t.Fatalf("listens=%d, closes=%d, attempts=%v, want 1, 0, %v",
				listens, listener.closes.Load(), attempts, want)
		}
		logged, err := os.ReadFile(filepath.Join(dir, "admin.log"))
		if err != nil {
			t.Fatal(err)
		}
		if n := strings.Count(string(logged), "ServicePort::accept"); n != 2 {
			t.Fatalf("accept log entries=%d, want one per transient error streak", n)
		}
	})
}

func TestAcceptRecoveryRebindsAfterPermanentError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		first := &acceptRecoveryListener{
			accept: func() (net.Conn, error) { return nil, errors.New("listener failed") },
			closed: make(chan struct{}),
		}
		second := &acceptRecoveryListener{closed: make(chan struct{})}
		second.accept = func() (net.Conn, error) {
			<-second.closed
			return nil, net.ErrClosed
		}
		// listenOn runs the rebind on the retry goroutine, which exits before synctest.Wait.
		var listens atomic.Int32
		const delay = 5 * time.Second
		startAcceptRecoveryTest(t, Options{BindRetry: delay, Listen: func(netip.AddrPort) (net.Listener, error) {
			n := listens.Add(1)
			if n == 1 {
				return first, nil
			}
			return second, nil
		}}, Service{Name: "accept recovery"})

		time.Sleep(delay - time.Nanosecond)
		synctest.Wait()
		if first.closes.Load() != 1 || listens.Load() != 1 {
			t.Fatalf("before retry: closes=%d, listens=%d, want 1 each", first.closes.Load(), listens.Load())
		}
		time.Sleep(time.Nanosecond)
		synctest.Wait()
		if listens.Load() != 2 || second.closes.Load() != 0 {
			t.Fatalf("after retry: listens=%d, closes of replacement=%d, want 2 and 0", listens.Load(), second.closes.Load())
		}
	})
}

func TestAcceptRecoveryStopsDuringBackoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		attempts := 0
		listener := &acceptRecoveryListener{
			closed: make(chan struct{}),
			accept: func() (net.Conn, error) {
				attempts++
				return nil, acceptExhaustedError()
			},
		}
		listens := 0
		m := startAcceptRecoveryTest(t, Options{Listen: func(netip.AddrPort) (net.Listener, error) {
			listens++
			return listener, nil
		}}, Service{Name: "accept recovery"})

		time.Sleep(1300 * time.Millisecond)
		synctest.Wait()
		if attempts != 9 || listens != 1 || listener.closes.Load() != 0 {
			t.Fatalf("before stop: attempts=%d, listens=%d, closes=%d, want 9, 1, 0",
				attempts, listens, listener.closes.Load())
		}
		at := time.Now()
		m.Stop()
		m.Wait()
		if attempts != 9 || listener.closes.Load() != 1 || time.Since(at) > time.Second {
			t.Fatalf("stop took %v, attempts=%d, closes=%d, want <=1s, 9, 1",
				time.Since(at), attempts, listener.closes.Load())
		}
	})
}
