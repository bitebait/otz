// SPDX-License-Identifier: GPL-3.0-or-later
package main

import (
	"context"
	"encoding/binary"
	"encoding/csv"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/netmsg"
	"github.com/bitebait/otz/internal/testclient"
	"io"
	"io/fs"
	"math/rand"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

const (
	resilienceSchema  = "pf-resilience/1"
	invalidClassCount = 6
	backpackSprite    = 2854 // 8.60 backpack client sprite.
)

var northWalk = func() []byte {
	pkt := make([]byte, 2+255)
	pkt[0] = 0x64
	pkt[1] = 255
	for i := 2; i < len(pkt); i++ {
		pkt[i] = 3
	}
	return pkt
}()
var say255 = strings.Repeat("a", 255)

type resilienceReport struct {
	Schema            string         `json:"schema"`
	Scenario          string         `json:"scenario"`
	IPs               int            `json:"ips"`
	SourceIPs         []string       `json:"source_ips"`
	Seed              int64          `json:"seed"`
	DurationS         float64        `json:"duration_s"`
	StartedUnixMS     int64          `json:"started_unix_ms"`
	EndedUnixMS       int64          `json:"ended_unix_ms"`
	RatePerS          float64        `json:"rate_per_s"`
	ConnectionsOpened int64          `json:"connections_opened"`
	Attempts          int64          `json:"attempts"`
	Actions           int64          `json:"actions"`
	OK                int64          `json:"ok"`
	Refused           int64          `json:"refused"`
	Timeouts          int64          `json:"timeouts"`
	ServerClosed      int64          `json:"server_closed"`
	ServerCloseMS     closeStats     `json:"server_close_ms"`
	Errors            map[string]int `json:"errors"`
	Refusals          map[string]int `json:"refusals"`
	Complete          bool           `json:"complete"`
}
type closeStats struct {
	P50 int64 `json:"p50"`
	Max int64 `json:"max"`
}
type resConfig struct {
	scenario     string
	login        string
	game         string
	ips          int
	sources      []net.IP
	duration     time.Duration
	workers      int
	maxConns     int
	accounts     string
	data         string
	seed         int64
	timeout      time.Duration
	dialInterval time.Duration
	ipOffset     int
	items        testclient.ItemInfo
}

func runResilience(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	cfg, err := parseResilience(args, stderr)
	if errors.Is(err, flag.ErrHelp) {
		return 0
	}
	if err != nil {
		return 2
	}
	accounts, err := readResilienceAccounts(cfg.accounts)
	if err != nil {
		fmt.Fprintln(stderr, "--accounts:", err)
		return 2
	}
	cfg.items, err = resilienceItemInfo(cfg.data)
	if err != nil {
		fmt.Fprintln(stderr, "--data:", err)
		return 2
	}
	rep := executeResilience(ctx, cfg, accounts)
	if err := json.NewEncoder(stdout).Encode(rep); err != nil {
		fmt.Fprintln(stderr, "write report:", err)
		return 1
	}
	if !rep.Complete {
		return 1
	}
	return 0
}
func parseResilience(args []string, stderr io.Writer) (resConfig, error) {
	f := flag.NewFlagSet("otz-loadgen resilience", flag.ContinueOnError)
	f.SetOutput(stderr)
	var cfg resConfig
	f.StringVar(&cfg.scenario, "scenario", "", "conn-idle, slow-header, login-burst, invalid-frames, oversize, costly-ops, or idle-sessions")
	f.StringVar(&cfg.login, "login", "127.0.0.1:7171", "login address (loopback)")
	f.StringVar(&cfg.game, "game", "127.0.0.1:7172", "game address (loopback)")
	f.IntVar(&cfg.ips, "ips", 0, "source address count, 1 or 32")
	f.DurationVar(&cfg.duration, "duration", 60*time.Second, "time at full intensity")
	f.IntVar(&cfg.workers, "workers", 64, "concurrent workers")
	f.IntVar(&cfg.maxConns, "max-conns", 4096, "live connection cap")
	f.StringVar(&cfg.accounts, "accounts", "", "CSV with account,password,character")
	f.StringVar(&cfg.data, "data", "", "datapack directory")
	f.Int64Var(&cfg.seed, "seed", 1, "invalid-frames class sequence seed")
	f.DurationVar(&cfg.timeout, "timeout", 5*time.Second, "dial and read timeout")
	f.DurationVar(&cfg.dialInterval, "dial-interval", 0, "minimum spacing between new session dials; 0 disables it")
	f.IntVar(&cfg.ipOffset, "ip-offset", 0, "shift the source block above 127.0.0.2; 0 keeps the first block")
	if err := f.Parse(args); err != nil {
		return resConfig{}, err
	}
	if err := cfg.validate(f.NArg()); err != nil {
		fmt.Fprintln(stderr, err)
		return resConfig{}, err
	}
	return cfg, nil
}
func (cfg *resConfig) validate(positional int) error {
	switch cfg.scenario {
	case "conn-idle", "slow-header", "login-burst", "invalid-frames", "oversize", "costly-ops", "idle-sessions":
	default:
		return errors.New("invalid --scenario")
	}
	if positional != 0 || (cfg.ips != 1 && cfg.ips != 32) || cfg.duration <= 0 || cfg.timeout <= 0 ||
		cfg.workers < 1 || cfg.maxConns < 1 || cfg.accounts == "" || cfg.data == "" || cfg.dialInterval < 0 {
		return errors.New("invalid flags: see --help")
	}
	login, err := loopbackAddress(cfg.login)
	if err != nil {
		return fmt.Errorf("--login: %w", err)
	}
	game, err := loopbackAddress(cfg.game)
	if err != nil {
		return fmt.Errorf("--game: %w", err)
	}
	info, err := os.Stat(cfg.data)
	if err != nil || !info.IsDir() {
		return errors.New("--data: expected a directory")
	}
	cfg.login, cfg.game = login, game
	sources, err := resilienceSourceIPs(cfg.ips, cfg.ipOffset)
	if err != nil {
		return err
	}
	cfg.sources = sources
	return nil
}

// resilienceSourceIPs starts at 127.0.0.2 and walks forward by offset.
// 127.0.0.1 stays free for the listener, and the block must end by .254.
func resilienceSourceIPs(n, offset int) ([]net.IP, error) {
	if offset < 0 || offset > 252 {
		return nil, errSourceRange
	}
	start := 2 + offset
	if err := sourceRangeOK(start, n); err != nil {
		return nil, err
	}
	out := make([]net.IP, n)
	for i := range out {
		out[i] = net.IPv4(127, 0, 0, byte(start+i)).To4()
	}
	return out, nil
}
func readResilienceAccounts(path string) ([]account, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	r := csv.NewReader(f)
	r.FieldsPerRecord = 3
	header, err := r.Read()
	if err != nil || header[0] != "account" || header[1] != "password" || header[2] != "character" {
		return nil, errors.New("expected header account,password,character")
	}
	var accounts []account
	names, characters := map[string]bool{}, map[string]bool{}
	for n := 1; ; n++ {
		row, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("missing or malformed record %d", n)
		}
		a := account{row[0], row[1], row[2]}
		name, char := strings.ToLower(a.name), strings.ToLower(a.character)
		if name == "" || char == "" || a.password == "" || len(name)+len(a.password)+len(a.character) > 104 ||
			strings.ContainsRune(a.name+a.character+a.password, 0) || names[name] || characters[char] {
			return nil, fmt.Errorf("invalid or duplicate account or character in record %d", n)
		}
		names[name], characters[char] = true, true
		accounts = append(accounts, a)
	}
	if len(accounts) == 0 {
		return nil, errors.New("no account records")
	}
	return accounts, nil
}
func executeResilience(parent context.Context, cfg resConfig, accounts []account) resilienceReport {
	start := time.Now()
	ctx, cancel := context.WithCancel(parent)
	e := newEngine(ctx, cancel, cfg, accounts)
	return e.execute(start)
}

type engine struct {
	ctx     context.Context
	cancel  context.CancelFunc
	cfg     resConfig
	accs    []account
	free    chan struct{}
	counts  counts
	wg      sync.WaitGroup
	ranFull atomic.Bool
	stopNew atomic.Bool
	rngMu   sync.Mutex
	rng     *rand.Rand
	ipSeq   atomic.Uint64
	portSeq atomic.Uint64
	jobSeq  atomic.Uint64
	// newTimer, when set, supplies the window deadline. Nil uses the real clock.
	newTimer func(time.Duration) (<-chan time.Time, func())
	// onWindowWait, when set, runs immediately before a non-fatal refusal waits out the window.
	onWindowWait func()
	// now, when set, is the clock for dial spacing. Nil uses the wall clock.
	now func() time.Time
	// paceTimer, when set, waits out a dial slot. Nil uses the wall clock.
	paceTimer func(time.Duration) (<-chan time.Time, func())
	// onDialSlot, when set, receives the time a dial is allowed to start.
	onDialSlot func(time.Time)
	paceMu     sync.Mutex
	nextDial   time.Time
}

func newEngine(ctx context.Context, cancel context.CancelFunc, cfg resConfig, accounts []account) *engine {
	e := &engine{
		ctx:    ctx,
		cancel: cancel,
		cfg:    cfg,
		accs:   accounts,
		free:   make(chan struct{}, cfg.maxConns),
		rng:    rand.New(rand.NewSource(cfg.seed)),
	}
	e.counts.errors = map[string]int{}
	e.counts.refusals = map[string]int{}
	buckets := int(cfg.duration.Milliseconds()) + 1
	if buckets < 1 {
		buckets = 1
	}
	e.counts.hist.buckets = make([]uint32, buckets)
	for range cfg.maxConns {
		e.free <- struct{}{}
	}
	return e
}
func (e *engine) run() {
	switch e.cfg.scenario {
	case "conn-idle":
		e.spawn(func() { e.loopHold(false) })
	case "slow-header":
		e.spawn(func() { e.loopHold(true) })
	case "login-burst":
		e.spawn(e.loopLogin)
	case "invalid-frames":
		e.spawn(e.loopFrames)
	case "oversize":
		e.spawn(e.loopOversize)
	case "costly-ops":
		e.loopCostly()
	case "idle-sessions":
		e.spawn(e.loopSessions)
	}
	e.wg.Wait()
}
func (e *engine) spawn(fn func()) {
	var wg sync.WaitGroup
	wg.Add(e.cfg.workers)
	for range e.cfg.workers {
		go func() {
			defer wg.Done()
			fn()
		}()
	}
	wg.Wait()
}
func (e *engine) acquire() bool {
	select {
	case <-e.ctx.Done():
		return false
	case <-e.free:
		return true
	}
}
func (e *engine) release() {
	select {
	case e.free <- struct{}{}:
	default:
	}
}
func (e *engine) nextIP() net.IP {
	n := e.ipSeq.Add(1) - 1
	return e.cfg.sources[int(n%uint64(len(e.cfg.sources)))]
}
func (e *engine) dial(addr string) (net.Conn, error) {
	d := net.Dialer{LocalAddr: &net.TCPAddr{IP: e.nextIP()}, Timeout: e.cfg.timeout}
	return d.DialContext(e.ctx, "tcp", addr)
}
func (e *engine) loopHold(slow bool) {
	for e.ctx.Err() == nil && !e.counts.fatal.Load() {
		if !e.acquire() {
			return
		}
		if e.ctx.Err() != nil {
			e.release()
			return
		}
		addr := e.cfg.login
		if e.portSeq.Add(1)%2 == 0 {
			addr = e.cfg.game
		}
		e.counts.attempts.Add(1)
		conn, err := e.dial(addr)
		if err != nil {
			e.release()
			e.noteErr(err)
			continue
		}
		e.counts.opened.Add(1)
		e.wg.Add(1)
		go e.keep(conn, slow, time.Now())
	}
}
func (e *engine) keep(conn net.Conn, slow bool, opened time.Time) {
	defer e.wg.Done()
	defer e.release()
	defer conn.Close()
	stop := context.AfterFunc(e.ctx, func() { _ = conn.Close() })
	defer stop()
	if slow {
		e.drip(conn, opened)
		return
	}
	_, _ = io.Copy(io.Discard, conn)
	if e.ctx.Err() == nil {
		e.counts.noteClose(opened)
	}
}
func (e *engine) drip(conn net.Conn, opened time.Time) {
	_ = conn.SetWriteDeadline(time.Now().Add(e.cfg.timeout))
	if _, err := conn.Write([]byte{0x01}); err != nil {
		e.noteLink(err, opened)
		return
	}
	readDone := make(chan struct{})
	go func() {
		_, _ = io.Copy(io.Discard, conn)
		close(readDone)
	}()
	tick := time.NewTicker(10 * time.Second)
	defer tick.Stop()
	var rnd uint32 = 1
	for {
		select {
		case <-e.ctx.Done():
			return
		case <-readDone:
			if e.ctx.Err() == nil {
				e.counts.noteClose(opened)
			}
			return
		case <-tick.C:
			rnd = rnd*1664525 + 1013904223
			_ = conn.SetWriteDeadline(time.Now().Add(e.cfg.timeout))
			if _, err := conn.Write([]byte{byte(rnd)}); err != nil {
				e.noteLink(err, opened)
				return
			}
		}
	}
}
func (e *engine) loopLogin() {
	for e.ctx.Err() == nil && !e.counts.fatal.Load() {
		n := e.jobSeq.Add(1) - 1
		a := e.accs[int(n/2)%len(e.accs)]
		password := a.password
		if n%2 == 1 {
			b := []byte(a.password)
			b[0] ^= 1
			password = string(b)
		}
		e.counts.attempts.Add(1)
		reply, err := testclient.LoginContext(e.ctx, e.cfg.login, testclient.LoginParams{
			Account: a.name, Password: password, Timeout: e.cfg.timeout, LocalIP: e.nextIP(),
		})
		if e.ctx.Err() != nil {
			return
		}
		if err != nil {
			e.noteErr(err)
			continue
		}
		if reply != nil && reply.Refusal != nil {
			e.counts.noteRefusal(reply.Refusal.Text)
			continue
		}
		e.counts.ok.Add(1)
	}
}
func (e *engine) loopFrames() {
	for e.ctx.Err() == nil && !e.counts.fatal.Load() {
		class := e.nextClass()
		if class == invalidClassCount-1 {
			e.frameGame()
			continue
		}
		e.frameLogin(class)
	}
}
func (e *engine) nextClass() int {
	e.rngMu.Lock()
	defer e.rngMu.Unlock()
	return e.rng.Intn(invalidClassCount)
}
func (e *engine) frameLogin(class int) {
	e.counts.attempts.Add(1)
	conn, err := e.dial(e.cfg.login)
	if err != nil {
		e.noteErr(err)
		return
	}
	defer conn.Close()
	e.counts.opened.Add(1)
	opened := time.Now()
	if err := writeInvalid(conn, class); err != nil {
		e.noteLink(err, opened)
		return
	}
	e.counts.packets.Add(1)
	e.waitClose(conn, opened, class == 2)
}
func writeInvalid(conn net.Conn, class int) error {
	switch class {
	case 0:
		_, err := conn.Write([]byte{0, 0})
		return err
	case 1:
		var hdr [2]byte
		binary.LittleEndian.PutUint16(hdr[:], netmsg.MaxSize+1)
		_, err := conn.Write(hdr[:])
		return err
	case 2:
		var hdr [3]byte
		binary.LittleEndian.PutUint16(hdr[:2], 64)
		hdr[2] = 1
		_, err := conn.Write(hdr[:])
		return err
	case 3:
		return writeAdler(conn, []byte{0x01}, 0xFFFFFFFF)
	default:
		payload := []byte{0xFE}
		return writeAdler(conn, payload, netmsg.AdlerChecksum(payload))
	}
}
func writeAdler(conn net.Conn, payload []byte, sum uint32) error {
	body := make([]byte, 4+len(payload))
	binary.LittleEndian.PutUint32(body, sum)
	copy(body[4:], payload)
	frame := make([]byte, 2+len(body))
	binary.LittleEndian.PutUint16(frame, uint16(len(body)))
	copy(frame[2:], body)
	_, err := conn.Write(frame)
	return err
}
func (e *engine) waitClose(conn net.Conn, opened time.Time, pause bool) {
	stop := context.AfterFunc(e.ctx, func() { _ = conn.Close() })
	defer stop()
	readDone := make(chan struct{})
	go func() {
		_, _ = io.Copy(io.Discard, conn)
		close(readDone)
	}()
	var timer <-chan time.Time
	if pause {
		t := time.NewTimer(time.Second)
		defer t.Stop()
		timer = t.C
	}
	select {
	case <-e.ctx.Done():
	case <-timer:
	case <-readDone:
		if e.ctx.Err() == nil {
			e.counts.noteClose(opened)
		}
	}
}
func (e *engine) frameGame() {
	e.counts.attempts.Add(1)
	a := e.accs[int(e.jobSeq.Add(1)-1)%len(e.accs)]
	game, err := testclient.DialGameContext(e.ctx, e.cfg.game, e.gameParams(a))
	if err != nil {
		e.noteErr(err)
		return
	}
	defer game.Close()
	e.counts.opened.Add(1)
	opened := time.Now()
	if err := game.Raw(0x01, 0xFF); err != nil {
		e.noteLink(err, opened)
		return
	}
	e.counts.packets.Add(1)
	e.drain(game, opened)
}
func (e *engine) gameParams(a account) testclient.GameParams {
	return testclient.GameParams{
		Account: a.name, Password: a.password, Character: a.character,
		LocalIP: e.nextIP(), Timeout: e.cfg.timeout, Items: e.cfg.items,
	}
}

// A datapack lets the session follow the world stream, including pings.
// A directory without items keeps the nil callback the protocol tests use.
func resilienceItemInfo(data string) (testclient.ItemInfo, error) {
	itemsDir := filepath.Join(data, "items")
	otb := filepath.Join(itemsDir, "items.otb")
	xmlPath := filepath.Join(itemsDir, "items.xml")
	for _, dir := range []string{data, itemsDir} {
		err := errIfNotDirectory(dir)
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		if err != nil {
			return nil, fmt.Errorf("items catalog %s: %w", dir, err)
		}
	}
	if _, err := os.Stat(otb); err != nil {
		// A missing catalog keeps the nil callback. Any other stat failure,
		// including a permission error, must not look like a missing file.
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("items catalog %s: %w", otb, err)
	}
	catalog, _, err := items.Load(otb, xmlPath, items.Options{})
	if err != nil {
		return nil, err
	}
	return func(cid uint16) testclient.ItemKind {
		it := catalog.ByClientID(int32(cid))
		if it == nil {
			return testclient.ItemKind{}
		}
		return testclient.ItemKind{
			HasCount: it.Stackable || it.IsSplash() || it.IsFluidContainer(),
			Ground:   it.IsGroundTile(),
			OnTop:    it.AlwaysOnTop,
		}
	}, nil
}

// Windows maps syscall.ENOTDIR to ERROR_PATH_NOT_FOUND, and that errno also
// matches fs.ErrNotExist. Stat each path component and report a file with a
// sentinel that matches ENOTDIR only, so a file is not a missing catalog.
func errIfNotDirectory(path string) error {
	fi, err := os.Stat(path)
	if err != nil {
		return err
	}
	if fi.IsDir() {
		return nil
	}
	return notDirectoryError{}
}

type notDirectoryError struct{}

// Error reports a path component that exists and is not a directory.
func (notDirectoryError) Error() string { return "not a directory" }

// Is matches syscall.ENOTDIR and not a missing path. On Windows that errno
// also matches fs.ErrNotExist, so this sentinel does not wrap it.
func (notDirectoryError) Is(target error) bool {
	return target == syscall.ENOTDIR
}

func (e *engine) drain(game *testclient.Game, opened time.Time) {
	stop := context.AfterFunc(e.ctx, func() { _ = game.Close() })
	defer stop()
	for e.ctx.Err() == nil {
		_, err := game.Recv()
		if e.ctx.Err() != nil {
			return
		}
		if errors.Is(err, testclient.ErrReadTimeout) {
			continue
		}
		if err != nil {
			e.counts.noteClose(opened)
			return
		}
	}
}
func (e *engine) loopOversize() {
	buf := make([]byte, 2+65535)
	lens := []int{netmsg.MaxSize, netmsg.MaxSize + 1, 65535}
	for e.ctx.Err() == nil && !e.counts.fatal.Load() {
		slot := int(e.jobSeq.Add(1)-1) % 6
		size := lens[slot%3]
		addr := e.cfg.login
		if slot%2 == 1 {
			addr = e.cfg.game
		}
		e.counts.attempts.Add(1)
		conn, err := e.dial(addr)
		if err != nil {
			e.noteErr(err)
			continue
		}
		e.counts.opened.Add(1)
		binary.LittleEndian.PutUint16(buf[:2], uint16(size))
		stop := context.AfterFunc(e.ctx, func() { _ = conn.Close() })
		_, err = conn.Write(buf[:2+size])
		stop()
		_ = conn.Close()
		if e.ctx.Err() != nil {
			return
		}
		if err != nil {
			e.noteErr(err)
			continue
		}
		e.counts.packets.Add(1)
	}
}
func (e *engine) loopCostly() {
	n := len(e.accs)
	if n > 8 {
		n = 8
	}
	if n > e.cfg.maxConns {
		n = e.cfg.maxConns
	}
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func(a account) {
			defer wg.Done()
			e.costly(a)
		}(e.accs[i])
	}
	wg.Wait()
}
func (e *engine) costly(a account) {
	for e.ctx.Err() == nil && !e.counts.fatal.Load() {
		// A burst on one address rearms the 10s block after the first refusal.
		if !e.waitDialTurn() {
			return
		}
		e.counts.attempts.Add(1)
		game, err := testclient.DialGameContext(e.ctx, e.cfg.game, e.gameParams(a))
		if err != nil {
			e.noteErr(err)
			continue
		}
		e.counts.opened.Add(1)
		e.play(game)
		_ = game.Close()
	}
}
func (e *engine) play(game *testclient.Game) {
	stop := context.AfterFunc(e.ctx, func() { _ = game.Close() })
	defer stop()
	for step := 0; e.ctx.Err() == nil; step = (step + 1) % 6 {
		if err := e.action(game, step); err != nil {
			if e.ctx.Err() == nil {
				e.noteLink(err, time.Now())
			}
			return
		}
		e.counts.actions.Add(1)
		if e.sawRefusal(e.poll(game)) {
			e.stopNew.Store(true)
			return
		}
	}
}
func (e *engine) action(game *testclient.Game, step int) error {
	switch step {
	case 0:
		return game.Raw(northWalk...)
	case 1:
		return game.Say(enums.SPEAK_SAY, say255)
	case 2:
		if err := game.OpenChannel(1); err != nil {
			return err
		}
		return game.CloseChannel(1)
	case 3:
		slot := testclient.InventoryPos(int(enums.SLOT_BACKPACK))
		if err := game.UseItem(slot, backpackSprite, 0, 0); err != nil {
			return err
		}
		cid := uint8(0)
		for id := range game.V.Containers {
			cid = id
			break
		}
		return game.CloseContainer(cid)
	case 4:
		for _, pos := range lookPositions(game.V, 20) {
			if err := game.Look(pos, 100, 0); err != nil {
				return err
			}
		}
		return nil
	default:
		return game.SetOutfit(testclient.Outfit{LookType: 128, Head: 78, Body: 69, Legs: 58, Feet: 76})
	}
}
func (e *engine) poll(game *testclient.Game) []testclient.Event {
	var all []testclient.Event
	for range 8 {
		evs, err := game.RecvFor(0)
		if err != nil || len(evs) == 0 {
			return all
		}
		all = append(all, evs...)
	}
	return all
}
func (e *engine) loopSessions() {
	for e.ctx.Err() == nil && !e.counts.fatal.Load() && !e.stopNew.Load() {
		if !e.waitDialTurn() {
			return
		}
		if !e.acquire() {
			return
		}
		if e.ctx.Err() != nil || e.stopNew.Load() {
			e.release()
			return
		}
		e.counts.attempts.Add(1)
		a := e.accs[int(e.jobSeq.Add(1)-1)%len(e.accs)]
		game, err := testclient.DialGameContext(e.ctx, e.cfg.game, e.gameParams(a))
		if err != nil {
			e.release()
			e.noteErr(err)
			continue
		}
		e.wg.Add(1)
		go e.holdSession(game, time.Now())
	}
}
func (e *engine) holdSession(game *testclient.Game, opened time.Time) {
	defer e.wg.Done()
	defer e.release()
	defer game.Close()
	stop := context.AfterFunc(e.ctx, func() { _ = game.Close() })
	defer stop()
	live := false
	for {
		evs, err := game.Recv()
		if e.ctx.Err() != nil {
			if !live {
				e.counts.opened.Add(1)
			}
			return
		}
		if e.sawRefusal(evs) {
			e.stopNew.Store(true)
			return
		}
		if !live {
			live = true
			e.counts.opened.Add(1)
		}
		if err == nil {
			continue
		}
		// A userspace read deadline is an idle socket. ETIMEDOUT is the transport
		// giving up, so the following bytes are not the next frame.
		if errors.Is(err, testclient.ErrReadTimeout) && !errors.Is(err, syscall.ETIMEDOUT) {
			continue
		}
		// A payload error is returned only after the whole frame was discarded,
		// so the next read stays aligned. A short frame, a rejected length or a
		// transport error does not; reading again would spin. Count that close once.
		if game.Closed || !payloadStillAligned(err) {
			e.counts.noteClose(opened)
			return
		}
		e.noteErr(err)
	}
}
func (e *engine) sawRefusal(evs []testclient.Event) bool {
	for _, ev := range evs {
		if ev.Op == 0x14 {
			e.counts.noteRefusal(ev.Text)
			return true
		}
	}
	return false
}
func (e *engine) noteErr(err error) {
	if err == nil || errors.Is(err, context.Canceled) || e.ctx.Err() != nil {
		return
	}
	if errors.Is(err, syscall.EMFILE) || errors.Is(err, syscall.ENFILE) {
		e.counts.fatal.Store(true)
		e.cancel()
		return
	}
	if isNetTimeout(err) {
		e.counts.timeouts.Add(1)
		return
	}
	if isClosed(err) {
		e.counts.serverClosed.Add(1)
		return
	}
	e.counts.addErr(errClass(err))
}
func (e *engine) noteLink(err error, opened time.Time) {
	if err == nil || e.ctx.Err() != nil {
		return
	}
	if isClosed(err) {
		e.counts.noteClose(opened)
		return
	}
	e.noteErr(err)
}

type counts struct {
	attempts, opened, ok, refused, timeouts, serverClosed, packets, actions atomic.Int64
	fatal                                                                   atomic.Bool
	mu                                                                      sync.Mutex
	errors                                                                  map[string]int
	refusals                                                                map[string]int
	hist                                                                    closeHist
}

func (c *counts) addErr(kind string) {
	c.mu.Lock()
	c.errors[kind]++
	c.mu.Unlock()
}
func (c *counts) noteRefusal(text string) {
	c.refused.Add(1)
	c.mu.Lock()
	c.refusals[text]++
	c.mu.Unlock()
}
func (c *counts) noteClose(opened time.Time) {
	c.serverClosed.Add(1)
	c.mu.Lock()
	c.hist.add(time.Since(opened))
	c.mu.Unlock()
}

type closeHist struct {
	buckets []uint32
	n       int64
	maxMS   int64
}

func (h *closeHist) add(d time.Duration) {
	ms := d.Milliseconds()
	if ms < 0 {
		ms = 0
	}
	if ms > h.maxMS {
		h.maxMS = ms
	}
	idx := ms
	if idx >= int64(len(h.buckets)) {
		idx = int64(len(h.buckets) - 1)
	}
	h.buckets[idx]++
	h.n++
}
func (h *closeHist) stats() (p50, max int64) {
	if h.n == 0 {
		return 0, 0
	}
	need := (h.n + 1) / 2
	var seen int64
	for i, n := range h.buckets {
		seen += int64(n)
		if seen >= need {
			return int64(i), h.maxMS
		}
	}
	return h.maxMS, h.maxMS
}
func (e *engine) report(start, end time.Time) resilienceReport {
	elapsed := end.Sub(start).Seconds()
	if elapsed <= 0 {
		elapsed = e.cfg.duration.Seconds()
	}
	rate, opened := e.rates(elapsed)
	sources := make([]string, len(e.cfg.sources))
	for i, ip := range e.cfg.sources {
		sources[i] = ip.String()
	}
	e.counts.mu.Lock()
	p50, maxMS := e.counts.hist.stats()
	errorsCopy := map[string]int{}
	refusalsCopy := map[string]int{}
	for k, v := range e.counts.errors {
		errorsCopy[k] = v
	}
	for k, v := range e.counts.refusals {
		refusalsCopy[k] = v
	}
	e.counts.mu.Unlock()
	return resilienceReport{
		Schema:            resilienceSchema,
		Scenario:          e.cfg.scenario,
		IPs:               e.cfg.ips,
		SourceIPs:         sources,
		Seed:              e.cfg.seed,
		DurationS:         e.cfg.duration.Seconds(),
		StartedUnixMS:     start.UnixMilli(),
		EndedUnixMS:       end.UnixMilli(),
		RatePerS:          rate,
		ConnectionsOpened: opened,
		Attempts:          e.counts.attempts.Load(),
		Actions:           e.counts.actions.Load(),
		OK:                e.counts.ok.Load(),
		Refused:           e.counts.refused.Load(),
		Timeouts:          e.counts.timeouts.Load(),
		ServerClosed:      e.counts.serverClosed.Load(),
		ServerCloseMS:     closeStats{P50: p50, Max: maxMS},
		Errors:            errorsCopy,
		Refusals:          refusalsCopy,
		Complete:          e.ranFull.Load() && !e.counts.fatal.Load(),
	}
}
func (e *engine) rates(elapsed float64) (float64, int64) {
	opened := e.counts.opened.Load()
	switch e.cfg.scenario {
	case "login-burst":
		opened = e.counts.attempts.Load()
		fallthrough
	case "conn-idle", "slow-header", "idle-sessions":
		return float64(e.counts.attempts.Load()) / elapsed, opened
	case "costly-ops":
		return float64(e.counts.actions.Load()) / elapsed, opened
	default:
		return float64(e.counts.packets.Load()) / elapsed, opened
	}
}
func isNetTimeout(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, os.ErrDeadlineExceeded) {
		return true
	}
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}
func isClosed(err error) bool {
	return errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, net.ErrClosed) ||
		errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.EPIPE)
}

// payloadStillAligned reports an error from a frame that was fully read.
// Truncation, a rejected outer length and a transport failure leave the
// stream unusable, so the caller stops instead of reading again.
func payloadStillAligned(err error) bool {
	if err == nil || (errors.Is(err, testclient.ErrReadTimeout) && !errors.Is(err, syscall.ETIMEDOUT)) {
		return true
	}
	if errors.Is(err, testclient.ErrTruncatedFrame) || isClosed(err) || rejectedOuterSize(err) || errors.Is(err, io.ErrClosedPipe) {
		return false
	}
	var ne net.Error
	return !errors.As(err, &ne)
}

// rejectedOuterSize matches the untyped length error. Only the two header
// bytes are discarded, so the following bytes are not the next frame.
func rejectedOuterSize(err error) bool {
	return err != nil && strings.HasPrefix(err.Error(), "testclient: invalid frame size (")
}
func errClass(err error) string {
	var op *net.OpError
	if errors.As(err, &op) && op.Op != "" {
		return op.Op
	}
	return "protocol"
}
