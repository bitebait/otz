// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/testclient"
)

const queueProfileSchema = "otz-queue-profile/1"

const (
	profileSlow    = "slow_client"
	profilePartial = "partial_write"
	profileRush    = "big_frame_rush"
)

var queueRunID = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

// queueProfileReport is the JSON document printed by queue-profile.
type queueProfileReport struct {
	Schema         string `json:"schema"`
	Profile        string `json:"profile"`
	RunID          string `json:"run_id"`
	Seed           int64  `json:"seed"`
	ElapsedMS      int64  `json:"elapsed_ms"`
	Complete       bool   `json:"complete"`
	FramesReceived int    `json:"frames_received"`
	WireBytes      int    `json:"wire_bytes"`
	PacedReads     int    `json:"paced_reads"`
	LargeFrames    int    `json:"large_frames"`
	Mismatches     int    `json:"mismatches"`
	Order          []int  `json:"order"`
	Timeout        bool   `json:"timeout"`
	RC             int    `json:"rc"`
}

type queueConfig struct {
	profile, runID, login, data, accounts, exclude, peer, manifest string
	duration, timeout, readInterval                                time.Duration
	seed                                                           int64
	bots, ramp, minFrame                                           int
	skipItems                                                      bool
	sessions                                                       []account
}

type queueFrame struct {
	op   byte
	text string
}

type queueCounts struct {
	frames, wire, paced, large int
	playable                   bool
	unexpected                 error
}

type queueManifest struct {
	ExpectedWireBytes []int `json:"expected_wire_bytes"`
}

func runQueueProfile(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	cfg, err := parseQueueProfile(args, stderr)
	if errors.Is(err, flag.ErrHelp) {
		return 0
	}
	if err != nil {
		return 2
	}
	started := time.Now()
	var rep queueProfileReport
	var code int
	if cfg.profile == profilePartial {
		rep, code = runPartialWrite(ctx, cfg, started, partialWriteDeps{
			dial: func(ctx context.Context, addr string, budget time.Duration) (net.Conn, error) {
				return (&net.Dialer{Timeout: budget}).DialContext(ctx, "tcp", addr)
			},
			now:  time.Now,
			wait: sleepCtx,
		})
	} else {
		rep, code = runGameQueueProfile(ctx, cfg, stderr)
	}
	if code == 2 {
		return 2
	}
	rep.ElapsedMS = time.Since(started).Milliseconds()
	if rep.ElapsedMS < 0 {
		rep.ElapsedMS = 0
	}
	if err := json.NewEncoder(stdout).Encode(rep); err != nil {
		fmt.Fprintln(stderr, "write report:", err)
		return 1
	}
	return code
}

func parseQueueProfile(args []string, stderr io.Writer) (queueConfig, error) {
	f := flag.NewFlagSet("otz-loadgen queue-profile", flag.ContinueOnError)
	f.SetOutput(stderr)
	var cfg queueConfig
	f.StringVar(&cfg.profile, "profile", "", "slow_client, partial_write, or big_frame_rush")
	f.StringVar(&cfg.runID, "run-id", "", "id shared with the fixture record")
	f.DurationVar(&cfg.duration, "duration", 0, "length of the check window")
	f.Int64Var(&cfg.seed, "seed", 1, "sequence seed")
	f.StringVar(&cfg.login, "login", "", "literal loopback login address")
	f.StringVar(&cfg.accounts, "accounts", "", "CSV with account,password,character")
	f.StringVar(&cfg.data, "data", "", "test datapack directory")
	f.IntVar(&cfg.bots, "bots", 1, "simultaneous sessions (1-1000)")
	f.IntVar(&cfg.ramp, "ramp", 4, "combined TCP opens per second (1-8)")
	f.DurationVar(&cfg.timeout, "timeout", 5*time.Second, "operation timeout")
	f.DurationVar(&cfg.readInterval, "read-interval", 0, "pause between paced reads")
	f.StringVar(&cfg.peer, "peer", "", "literal loopback address of the partial-write fixture")
	f.IntVar(&cfg.minFrame, "min-frame-bytes", 0, "minimum framed size of a large map frame")
	f.StringVar(&cfg.manifest, "manifest", "", "JSON file with expected_wire_bytes")
	f.StringVar(&cfg.exclude, "exclude-accounts", "", "CSV of accounts that must not overlap this profile")
	f.BoolVar(&cfg.skipItems, "skip-items-version", true, "load items.otb when its client version is not 8.60")
	f.Usage = func() {
		fmt.Fprintln(f.Output(), "Usage: otz-loadgen queue-profile --profile slow_client|partial_write|big_frame_rush --run-id ID --duration D --seed N")
		fmt.Fprintln(f.Output(), "Loopback checks for a slow client, a partial write, or large map frames.")
		f.PrintDefaults()
	}
	if err := f.Parse(args); err != nil {
		return queueConfig{}, err
	}
	if err := cfg.validate(f); err != nil {
		fmt.Fprintln(stderr, err)
		return queueConfig{}, err
	}
	return cfg, nil
}

func (cfg *queueConfig) validate(f *flag.FlagSet) error {
	if f.NArg() != 0 {
		return errors.New("unexpected arguments")
	}
	if !queueRunID.MatchString(cfg.runID) || cfg.seed < 0 || cfg.duration <= 0 {
		return errors.New("invalid run id, seed, or duration")
	}
	allowed := map[string]bool{"profile": true, "run-id": true, "duration": true, "seed": true}
	switch cfg.profile {
	case profileSlow:
		allow(allowed, "login", "data", "accounts", "bots", "ramp", "timeout", "read-interval", "exclude-accounts", "skip-items-version")
	case profilePartial:
		allow(allowed, "peer", "timeout")
	case profileRush:
		allow(allowed, "login", "data", "accounts", "bots", "ramp", "timeout", "min-frame-bytes", "manifest", "exclude-accounts", "skip-items-version")
	default:
		return errors.New("invalid profile")
	}
	var extra []string
	f.Visit(func(fl *flag.Flag) {
		if !allowed[fl.Name] {
			extra = append(extra, fl.Name)
		}
	})
	if len(extra) != 0 {
		return fmt.Errorf("options not used by %s: %s", cfg.profile, strings.Join(extra, ", "))
	}
	if cfg.profile == profilePartial {
		peer, err := literalLoopback(cfg.peer)
		if err != nil {
			return fmt.Errorf("--peer: %w", err)
		}
		cfg.peer = peer
		if cfg.timeout <= 0 {
			return errors.New("invalid timeout")
		}
		return nil
	}
	if cfg.bots < 1 || cfg.bots > 1000 || cfg.ramp < 1 || cfg.ramp > 8 || cfg.timeout <= 0 || cfg.accounts == "" || cfg.data == "" || cfg.exclude == "" {
		return errors.New("invalid session flags: see --help")
	}
	login, err := literalLoopback(cfg.login)
	if err != nil {
		return fmt.Errorf("--login: %w", err)
	}
	cfg.login = login
	if _, err := os.Stat(filepath.Join(cfg.data, "items", "items.otb")); err != nil {
		return errors.New("datapack is missing items.otb")
	}
	if _, err := os.Stat(filepath.Join(cfg.data, "items", "items.xml")); err != nil {
		return errors.New("datapack is missing items.xml")
	}
	sessions, err := readAccounts(cfg.accounts, cfg.bots)
	if err != nil {
		return fmt.Errorf("--accounts: %w", err)
	}
	reserved, err := readAccountFile(cfg.exclude)
	if err != nil {
		return fmt.Errorf("--exclude-accounts: %w", err)
	}
	if accountsOverlap(sessions, reserved) {
		return errors.New("profile accounts overlap the excluded list")
	}
	cfg.sessions = sessions
	if cfg.profile == profileSlow {
		if cfg.readInterval <= 0 || cfg.readInterval >= cfg.timeout || cfg.readInterval >= cfg.duration {
			return errors.New("read interval must be positive and shorter than the timeout and the duration")
		}
		return nil
	}
	if cfg.minFrame <= 0 {
		return errors.New("min-frame-bytes must be positive")
	}
	return loadQueueManifest(cfg.manifest, cfg.minFrame)
}

func allow(dst map[string]bool, names ...string) {
	for _, name := range names {
		dst[name] = true
	}
}

func literalLoopback(raw string) (string, error) {
	host, port, err := net.SplitHostPort(raw)
	if err != nil {
		return "", errors.New("expected a literal loopback IP and a TCP port")
	}
	ip, err := netip.ParseAddr(host)
	if err != nil || ip.Zone() != "" || !ip.Unmap().IsLoopback() {
		return "", errors.New("expected a literal loopback IP and a TCP port")
	}
	p, err := strconv.ParseUint(port, 10, 16)
	if err != nil || p == 0 {
		return "", errors.New("expected a literal loopback IP and a TCP port")
	}
	return netip.AddrPortFrom(ip.Unmap(), uint16(p)).String(), nil
}

func readAccountFile(path string) ([]account, error) {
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
	for {
		row, err := r.Read()
		if errors.Is(err, io.EOF) {
			return accounts, nil
		}
		if err != nil {
			return nil, fmt.Errorf("malformed record %d", len(accounts)+1)
		}
		a := account{row[0], row[1], row[2]}
		name, char := strings.ToLower(a.name), strings.ToLower(a.character)
		if name == "" || char == "" || a.password == "" || len(name)+len(a.password)+len(a.character) > 104 ||
			strings.ContainsRune(a.name+a.character+a.password, 0) || names[name] || characters[char] {
			return nil, fmt.Errorf("invalid or duplicate account or character in record %d", len(accounts)+1)
		}
		names[name], characters[char] = true, true
		accounts = append(accounts, a)
	}
}

func accountsOverlap(profile, reserved []account) bool {
	names, chars := map[string]bool{}, map[string]bool{}
	for _, a := range reserved {
		names[strings.ToLower(a.name)] = true
		chars[strings.ToLower(a.character)] = true
	}
	for _, a := range profile {
		if names[strings.ToLower(a.name)] || chars[strings.ToLower(a.character)] {
			return true
		}
	}
	return false
}

func loadQueueManifest(path string, minFrame int) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("--manifest: %w", err)
	}
	var doc queueManifest
	if err := json.Unmarshal(raw, &doc); err != nil || len(doc.ExpectedWireBytes) == 0 {
		return errors.New("manifest is missing expected frame sizes")
	}
	minSize := doc.ExpectedWireBytes[0]
	for _, n := range doc.ExpectedWireBytes {
		if n <= 0 {
			return errors.New("manifest frame size must be positive")
		}
		if n < minSize {
			minSize = n
		}
	}
	if minSize != minFrame {
		return errors.New("min-frame-bytes does not match the manifest")
	}
	return nil
}

func newQueueReport(cfg queueConfig) queueProfileReport {
	return queueProfileReport{
		Schema: queueProfileSchema, Profile: cfg.profile, RunID: cfg.runID, Seed: cfg.seed, Order: []int{},
	}
}

func partialWriteExpect(seed int64) []queueFrame {
	note := fmt.Sprintf("note-%d", seed)
	body := fmt.Sprintf("body-%d-", seed)
	const width = 48
	if len(body) > width {
		body = body[:width]
	}
	for len(body) < width {
		body += "x"
	}
	return []queueFrame{{0x14, note}, {0x15, body}, {0x28, ""}}
}

// partialWriteDeps is the dial, clock and wait for one partial-write run.
// wait runs once after the frames match, even when the remainder is zero or negative.
type partialWriteDeps struct {
	dial func(context.Context, string, time.Duration) (net.Conn, error)
	now  func() time.Time
	wait func(context.Context, time.Duration) bool
}

func runPartialWrite(ctx context.Context, cfg queueConfig, started time.Time, deps partialWriteDeps) (queueProfileReport, int) {
	rep := newQueueReport(cfg)
	budget := cfg.timeout
	if cfg.duration < budget {
		budget = cfg.duration
	}
	conn, err := deps.dial(ctx, cfg.peer, budget)
	if err != nil {
		rep.Mismatches = 1
		rep.RC = 1
		return rep, 1
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	var wires int
	g := testclient.SessionWith(conn, testclient.GameParams{
		Timeout: budget,
		OnFrameRead: func(wire uint16, _ []testclient.Event) {
			wires += int(wire)
			rep.FramesReceived++
		},
	})
	want := partialWriteExpect(cfg.seed)
	var got []queueFrame
	for len(got) < len(want) {
		if ctx.Err() != nil {
			rep.RC = 1
			return rep, 1
		}
		evs, err := g.Recv()
		if err != nil {
			if errors.Is(err, testclient.ErrReadTimeout) {
				rep.Timeout = true
			}
			break
		}
		for _, ev := range evs {
			got = append(got, queueFrame{ev.Op, ev.Text})
		}
	}
	rep.WireBytes = wires
	rep.Order = frameOps(got)
	rep.Mismatches = frameMismatches(want, got)
	if ctx.Err() != nil || rep.Timeout || rep.Mismatches != 0 || len(got) != len(want) {
		if rep.Mismatches == 0 && (rep.Timeout || len(got) != len(want)) {
			rep.Mismatches++
		}
		rep.RC = 1
		return rep, 1
	}
	// Frames already matched. Ask wait even when no time remains.
	if !deps.wait(ctx, cfg.duration-deps.now().Sub(started)) {
		rep.RC = 1
		return rep, 1
	}
	rep.Complete = true
	return rep, 0
}

func frameOps(frames []queueFrame) []int {
	out := make([]int, len(frames))
	for i, frame := range frames {
		out[i] = int(frame.op)
	}
	return out
}

func frameMismatches(want, got []queueFrame) int {
	n := 0
	if len(want) != len(got) {
		n++
	}
	limit := min(len(want), len(got))
	for i := 0; i < limit; i++ {
		if want[i].op != got[i].op || want[i].text != got[i].text {
			n++
		}
	}
	return n
}

func runGameQueueProfile(ctx context.Context, cfg queueConfig, stderr io.Writer) (queueProfileReport, int) {
	rep := newQueueReport(cfg)
	catalog, _, err := items.Load(
		filepath.Join(cfg.data, "items", "items.otb"),
		filepath.Join(cfg.data, "items", "items.xml"),
		items.Options{SkipItemsVersion: cfg.skipItems},
	)
	if err != nil {
		fmt.Fprintln(stderr, "--data:", err)
		return rep, 2
	}
	info := catalogInfo(catalog)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	r := &round{
		options: options{login: cfg.login, timeout: cfg.timeout, bots: cfg.bots, ramp: cfg.ramp, duration: cfg.duration},
		ctx:     ctx, cancel: cancel, items: info, grants: make(chan struct{}),
	}
	rampDone := make(chan struct{})
	go func() {
		defer close(rampDone)
		r.openSlots()
	}()
	results := make(chan queueCounts, len(cfg.sessions))
	for _, a := range cfg.sessions {
		go func(a account) { results <- runQueueSession(r, cfg, a, info) }(a)
	}
	playable := 0
	for range cfg.sessions {
		got := <-results
		rep.FramesReceived += got.frames
		rep.WireBytes += got.wire
		rep.PacedReads += got.paced
		rep.LargeFrames += got.large
		if got.unexpected != nil {
			rep.Mismatches++
		}
		if got.playable {
			playable++
		}
	}
	cancel()
	<-rampDone
	if playable != len(cfg.sessions) || rep.Mismatches != 0 {
		rep.RC = 1
		return rep, 1
	}
	if cfg.profile == profileSlow && rep.PacedReads < 1 {
		rep.RC = 1
		return rep, 1
	}
	if cfg.profile == profileRush && rep.LargeFrames < 2 {
		rep.RC = 1
		return rep, 1
	}
	rep.Complete = true
	return rep, 0
}

func catalogInfo(catalog *items.Catalog) testclient.ItemInfo {
	return func(cid uint16) testclient.ItemKind {
		it := catalog.ByClientID(int32(cid))
		if it == nil {
			return testclient.ItemKind{}
		}
		return testclient.ItemKind{
			HasCount: it.Stackable || it.IsSplash() || it.IsFluidContainer(),
			Ground:   it.IsGroundTile(), OnTop: it.AlwaysOnTop,
		}
	}
}

func runQueueSession(r *round, cfg queueConfig, a account, info testclient.ItemInfo) (out queueCounts) {
	if !r.open(r.ctx) {
		out.unexpected = r.ctx.Err()
		return out
	}
	endpoint, acc, failure, _, err := r.loginCharacter(a)
	if err != nil || failure != "" || endpoint == "" {
		out.unexpected = err
		if out.unexpected == nil {
			out.unexpected = errors.New("login was not accepted")
		}
		return out
	}
	var pacing bool
	g, err := testclient.DialGameContext(r.ctx, endpoint, testclient.GameParams{
		Account: acc.name, Password: acc.password, Character: acc.character,
		Items: info, Timeout: cfg.timeout,
		OnFrameRead: func(wire uint16, evs []testclient.Event) {
			out.frames++
			out.wire += int(wire)
			if pacing {
				out.paced++
			}
			if cfg.profile == profileRush && int(wire) >= cfg.minFrame && hasMap(evs) {
				out.large++
			}
		},
	})
	if err != nil {
		out.unexpected = err
		return out
	}
	defer g.Close()
	stop := context.AfterFunc(r.ctx, func() { _ = g.Close() })
	defer stop()
	failure, _, err = enterGame(r.ctx, g, cfg.timeout)
	if err != nil || failure != "" {
		out.unexpected = err
		if out.unexpected == nil {
			out.unexpected = errors.New("game entry was not accepted")
		}
		return out
	}
	out.playable = true
	pacing = true
	deadline := time.Now().Add(cfg.duration)
	if cfg.profile == profileSlow {
		for r.ctx.Err() == nil {
			left := time.Until(deadline)
			if left <= 0 {
				break
			}
			wait := cfg.readInterval
			if wait > left {
				wait = left
			}
			if !sleepCtx(r.ctx, wait) {
				break
			}
			if err := drainGame(g, r.ctx, cfg.readInterval); err != nil {
				out.unexpected = err
				return out
			}
		}
	} else if err := drainGame(g, r.ctx, time.Until(deadline)); err != nil {
		out.unexpected = err
		return out
	}
	if r.ctx.Err() != nil {
		out.unexpected = r.ctx.Err()
	}
	return out
}

func hasMap(evs []testclient.Event) bool {
	for _, ev := range evs {
		if ev.Op == 0x64 {
			return true
		}
	}
	return false
}

func drainGame(g *testclient.Game, ctx context.Context, budget time.Duration) error {
	if budget < 0 {
		budget = 0
	}
	end := time.Now().Add(budget)
	for ctx.Err() == nil {
		left := time.Until(end)
		if left <= 0 {
			return nil
		}
		_, err := g.RecvFor(left)
		if err == nil {
			continue
		}
		if errors.Is(err, testclient.ErrReadTimeout) {
			return nil
		}
		if ctx.Err() != nil && errors.Is(err, net.ErrClosed) {
			return nil
		}
		return err
	}
	return nil
}

// sleepCtx reports whether ctx is still active after d. A non-positive d does not block.
func sleepCtx(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
