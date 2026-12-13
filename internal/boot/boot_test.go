// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"database/sql"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/server/servertest"
	"github.com/bitebait/otz/internal/testclient"
	"github.com/bitebait/otz/internal/world"
	_ "modernc.org/sqlite" // Same driver as internal/db, used here to create the test schema.
)

// syncBuf is the goroutine-safe test console.
type syncBuf struct {
	mu      sync.Mutex
	b       strings.Builder
	changed chan struct{}
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n, err := s.b.Write(p)
	if s.changed != nil {
		close(s.changed)
		s.changed = nil
	}
	return n, err
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// waitFor waits for a console write containing the marker at or after offset.
func (s *syncBuf) waitFor(t *testing.T, offset int, marker string, timeout time.Duration) {
	t.Helper()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		s.mu.Lock()
		found := strings.Contains(s.b.String()[offset:], marker)
		if s.changed == nil {
			s.changed = make(chan struct{})
		}
		changed := s.changed
		s.mu.Unlock()
		if found {
			return
		}
		select {
		case <-changed:
		case <-timer.C:
			t.Fatalf("console did not report %q: %s", marker, s.String())
		case <-t.Context().Done():
			t.Fatal(t.Context().Err())
		}
	}
}

// waitForCount waits until the console holds at least n writes of the marker.
func (s *syncBuf) waitForCount(t *testing.T, marker string, n int) {
	t.Helper()
	deadline := servertest.Deadline(t)
	for {
		s.mu.Lock()
		found := strings.Count(s.b.String(), marker) >= n
		if s.changed == nil {
			s.changed = make(chan struct{})
		}
		changed := s.changed
		s.mu.Unlock()
		if found {
			return
		}
		select {
		case <-changed:
		case <-deadline:
			t.Fatalf("console reported %q fewer than %d times: %s", marker, n, s.String())
		}
	}
}

func waitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	poll := time.NewTicker(time.Millisecond)
	defer poll.Stop()
	timeout := time.NewTimer(2 * time.Second)
	defer timeout.Stop()
	for !cond() {
		select {
		case <-poll.C:
		case <-timeout.C:
			t.Fatalf("timeout waiting for %s", what)
		}
	}
}

// refRoot is the original datapack outside Git. Tests skip if it is absent.
func refRoot(t testing.TB) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", "..", "reference", "3777"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "data", "items", "items.otb")); err != nil {
		t.Skip("reference/3777 absent")
	}
	return root
}

const testLoopback = "127.0.0.1"

func listenTestPorts(t testing.TB, n int) ([]int, map[uint16]net.Listener) {
	t.Helper()
	return listenTestPortsOn(t, n, testLoopback)
}

func listenTestPortsOn(t testing.TB, n int, host string) ([]int, map[uint16]net.Listener) {
	t.Helper()
	listeners := make(map[uint16]net.Listener, n)
	ports := make([]int, 0, n)
	for i := 0; i < n; i++ {
		l, err := net.Listen("tcp4", net.JoinHostPort(host, "0"))
		if err != nil {
			for _, l := range listeners {
				l.Close()
			}
			t.Fatal(err)
		}
		port := l.Addr().(*net.TCPAddr).Port
		listeners[uint16(port)] = l
		ports = append(ports, port)
	}
	return ports, listeners
}

// makeSQLite initializes an on-disk DB since the server's SQLite never creates the file.
// Drop the malformed Account Manager insert from the fixture SQL before running it.
func makeSQLite(t testing.TB, root, file string) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(root, "schemas", "sqlite.sql"))
	if err != nil {
		t.Skip("schemas/sqlite.sql absent")
	}
	var keep []string
	for _, line := range strings.Split(string(raw), "\n") {
		if strings.HasPrefix(line, `INSERT INTO "players" VALUES (1, 'Account Manager'`) {
			continue
		}
		keep = append(keep, line)
	}
	d, err := sql.Open("sqlite", file)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	tx, err := d.Begin()
	if err != nil {
		t.Fatalf("begin schema transaction: %v", err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec(strings.Join(keep, "\n")); err != nil {
		t.Fatalf("schema: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit schema: %v", err)
	}
}

// testEnv sets up config.lua.dist with overrides, SQLite and logs in a test temp directory,
// and binds to loopback.
type testEnv struct {
	opts   Options
	out    *syncBuf
	ports  []int
	dir    string
	dbFile string
}

func newReservedEnv(t *testing.T, extra string) *testEnv {
	t.Helper()
	root := refRoot(t)
	t.Chdir(root)
	return newTestEnv(t, root, extra, true)
}

func newTestEnv(t *testing.T, root, extra string, reservePorts bool) *testEnv {
	t.Helper()
	if reservePorts {
		return newTestEnvOn(t, root, extra, testLoopback)
	}
	return newTestEnvOn(t, root, extra, "")
}

func newTestEnvOn(t *testing.T, root, extra, host string) *testEnv {
	t.Helper()
	dir := t.TempDir()
	dbFile := filepath.Join(dir, "test.s3db")
	makeSQLite(t, root, dbFile)
	ports := make([]int, 4)
	var listen func(netip.AddrPort) (net.Listener, error)
	if host != "" {
		ports, listen = reserveTestPorts(t, host)
	}

	dist, err := os.ReadFile(filepath.Join(root, "config.lua.dist"))
	if err != nil {
		t.Fatal(err)
	}
	cfg := string(dist) + "\n" +
		"ip = \"127.0.0.1\"\n" +
		"sqlType = \"sqlite\"\n" +
		"sqlFile = " + strconv.Quote(dbFile) + "\n" +
		"logsDirectory = " + strconv.Quote(filepath.Join(dir, "logs")+"/") + "\n" +
		"loginPort = " + strconv.Itoa(ports[0]) + "\n" +
		"gamePort = " + strconv.Itoa(ports[1]) + "\n" +
		"statusPort = " + strconv.Itoa(ports[2]) + "\n" +
		"managerPort = " + strconv.Itoa(ports[3]) + "\n" +
		"adminPort = 0\n" + extra
	cfgFile := filepath.Join(dir, "config.lua")
	if err := os.WriteFile(cfgFile, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	out := &syncBuf{}
	checkDatapackConsoleDiagnostics(t, out)
	return &testEnv{
		opts: Options{
			Overrides:     config.Overrides{ConfigFile: cfgFile},
			Stdout:        out,
			ForceLoopback: true,
			listen:        listen,
		},
		out: out, ports: ports, dir: dir, dbFile: dbFile,
	}
}

func reserveTestPorts(t *testing.T, host string) ([]int, func(netip.AddrPort) (net.Listener, error)) {
	t.Helper()
	ports, listeners := listenTestPortsOn(t, 4, host)
	return ports, takeTestListeners(t, listeners)
}

func takeTestListeners(t *testing.T, listeners map[uint16]net.Listener) func(netip.AddrPort) (net.Listener, error) {
	t.Helper()
	var mu sync.Mutex
	t.Cleanup(func() {
		mu.Lock()
		defer mu.Unlock()
		for _, l := range listeners {
			l.Close()
		}
	})
	return func(addr netip.AddrPort) (net.Listener, error) {
		mu.Lock()
		defer mu.Unlock()
		l, ok := listeners[addr.Port()]
		if !ok {
			return nil, fmt.Errorf("test port %d not reserved", addr.Port())
		}
		delete(listeners, addr.Port())
		return l, nil
	}
}

func checkedLoopbackListener(t *testing.T, listen func(netip.AddrPort) (net.Listener, error), addr netip.AddrPort) (net.Listener, error) {
	t.Helper()
	l, err := listen(addr)
	if err == nil {
		want := netip.AddrPortFrom(netip.MustParseAddr(testLoopback), addr.Port())
		if l != nil {
			if tcp, ok := l.Addr().(*net.TCPAddr); ok && tcp.IP.Equal(net.IPv4(127, 0, 0, 1)) && tcp.Port == int(addr.Port()) {
				return l, nil
			}
			_ = l.Close()
		}
		err = fmt.Errorf("expected reserved listener at %v, got %v", want, l)
	}
	t.Errorf("Listen %v: %v", addr, err)
	return nil, err
}

func restartTestEnv(t *testing.T, opts Options) *testEnv {
	t.Helper()
	// The previous boot owned and closed its listeners.
	ports, listen := reserveTestPorts(t, testLoopback)
	out := &syncBuf{}
	checkDatapackConsoleDiagnostics(t, out)
	opts.Stdout = out
	opts.listen = listen
	opts.Overrides.LoginPort = int32(ports[0])
	opts.Overrides.GamePort = int32(ports[1])
	opts.Overrides.StatusPort = int32(ports[2])
	opts.Overrides.ManagerPort = int32(ports[3])
	return &testEnv{opts: opts, out: out, ports: ports}
}

// requireInOrder checks console fragments in the given order.
func requireInOrder(t *testing.T, out string, parts ...string) {
	t.Helper()
	pos := 0
	for _, p := range parts {
		i := strings.Index(out[pos:], p)
		if i < 0 {
			t.Errorf("Missed %q (or out of order) from offset %d", p, pos)
			continue
		}
		pos += i + len(p)
	}
}

func bootTestServer(t *testing.T, env *testEnv) *Server {
	t.Helper()
	s, err := Boot(env.opts)
	if err != nil {
		t.Fatalf("Boot: %v\n%s", err, env.out.String())
	}
	t.Cleanup(s.Close)
	return s
}

func TestBootLoadsDatapackAndStartsLoopbackListeners(t *testing.T) {
	env := newReservedEnv(t, "")
	s := bootTestServer(t, env)
	out := env.out.String()
	t.Logf("console:\n%s", out)

	requireInOrder(t, out,
		"OTZ "+enums.Version()+" (",
		"Protocol 8.60 (TFS 0.4)",
		"By BiteBait & OTZ Contributors",
		"GPL-3.0 | github.com/bitebait/otz",
		strings.Repeat("-", 64),
		">> Loading config (",
		">> Opening logs",
		"  Config   ",
		"> Using plaintext encryption",
		">> Loading RSA key",
		">> Starting SQL connection",
		">> Running Database Manager",
		"  Database ",
		">> Loading items (OTB)",
		">> Loading items (XML)",
		"  Items    ",
		">> Loading groups",
		">> Loading vocations",
		">> Loading outfits",
		">> Loading chat channels",
		">> Loading script systems",
		">> Loading mods...",
		">> Loading experience stages",
		">> Loading monsters",
		"  Scripts  ",
		">> Loading map and spawns...",
		"> Map size: ",
		"> Map descriptions:",
		"> Map loading time: ",
		"> Data parsing time: ",
		"  Map      ",
		">> Checking world type... Open PvP",
		">> Initializing game state and binding services...",
		"  World    ",
		"> Force loopback: binding only 127.0.0.1",
		"> Bound ports: ",
		"  Network  ",
		">> All systems ready, starting server...",
	)
	for _, bad := range []string{"> ERROR", "[Error", "FATAL", "panic"} {
		if strings.Contains(out, bad) {
			t.Errorf("console has %q", bad)
		}
	}
	// Lists use comma and space, with no tab or trailing separator.
	if !regexp.MustCompile(`(?m)^\[\d\d:\d\d:\d\d\] > Bound ports: \d+(, \d+)*\r?$`).MatchString(out) {
		t.Errorf("bound ports line has the wrong separators:\n%s", out)
	}
	if !regexp.MustCompile(`(?m)^\[\d\d:\d\d:\d\d\] > Map descriptions:\r?$`).MatchString(out) {
		t.Error("map descriptions header has trailing space or is missing")
	}
	// The loopback boot may print no local addresses; TestIPListLocalAddressLine pins the exact line.
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "> Local IP address(es): ") &&
			!regexp.MustCompile(`^\[\d\d:\d\d:\d\d\] > Local IP address\(es\): [^\s,]+(, [^\s,]+)*\r?$`).MatchString(line) {
			t.Errorf("local address line has the wrong separators: %q", line)
		}
	}

	if s.Game.Map.TileCount() == 0 || s.Game.Towns.Len() == 0 || s.Game.Houses.Len() == 0 {
		t.Errorf("empty map: tiles=%d towns=%d houses=%d", s.Game.Map.TileCount(), s.Game.Towns.Len(), s.Game.Houses.Len())
	}
	if s.Game.WorldType() != world.WORLDTYPE_OPEN {
		t.Errorf("type of world = %d", s.Game.WorldType())
	}
	if st := s.Status.State(); st != world.GAMESTATE_NORMAL {
		t.Errorf("status = %d, expected NORMAL", st)
	}
	if s.Monsters == nil || s.Monsters.Len() == 0 || s.Vocations == nil || s.Items == nil {
		t.Error("incomplete load")
	}
	if s.Game.Monsters != s.Monsters || s.Game.Stages != s.Stages {
		t.Error("loaded catalogs did not reach the game")
	}
	if stages, ok := (reloader{s}).Stages(); stages != nil || !ok {
		t.Error("reload with deactivated stages should preserve the previous table")
	}
	if len(s.Spawns) == 0 || len(s.Npcs) == 0 || s.Houses == nil || len(s.Houses.List) == 0 {
		t.Errorf("spawns=%d npcs=%d", len(s.Spawns), len(s.Npcs))
	}
	if s.Raids == nil || s.Quests == nil {
		t.Error("raids/quests not loaded during INIT")
	}
	// Load mod monsters before the base index so both sets stay in the catalog.
	for _, name := range []string{"Bad Bug", "Bad Rabbit", "Hero Hacker", "Training Monk"} {
		if s.Monsters == nil || s.Monsters.Get(name) == nil {
			t.Errorf("missing mod %q monster from the catalog", name)
		}
	}
	if s.Game.Spawns == nil {
		t.Error("Spawns not published in World (SetSpawns)")
	}
	if got := len(s.Services.Ports()); got != 4 {
		t.Errorf("doors = %v", s.Services.Ports())
	}
	// Every listener binds to 127.0.0.1.
	for _, a := range s.Services.Addrs() {
		if ta, ok := a.(*net.TCPAddr); !ok || !ta.IP.IsLoopback() {
			t.Errorf("listener out of loopback: %v", a)
		}
	}
}

func TestBootRunsStartupScriptsWithGameQueueOwnership(t *testing.T) {
	env := newReservedEnv(t, "")
	root := filepath.Join(refRoot(t), "data")
	data := filepath.Join(env.dir, "data")
	events := filepath.Join(data, "globalevents")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(filepath.Join(events, "scripts"), 0o755))
	entries, err := os.ReadDir(root)
	must(err)
	for _, entry := range entries {
		if entry.Name() != "globalevents" {
			must(os.Symlink(filepath.Join(root, entry.Name()), filepath.Join(data, entry.Name())))
		}
	}
	must(os.WriteFile(filepath.Join(events, "globalevents.xml"), []byte(
		`<globalevents><globalevent name="queue" type="startup" event="script" value="queue.lua"/></globalevents>`), 0o600))
	must(os.WriteFile(filepath.Join(events, "scripts", "queue.lua"), []byte(`
function onStartup()
	doCleanMap()
	setGlobalStorageValue(88772, "786")
	return true
end`), 0o600))
	cfg := env.opts.Overrides.ConfigFile
	contents, err := os.ReadFile(cfg)
	must(err)
	must(os.WriteFile(cfg, append(contents, "\ndataDirectory = "+strconv.Quote(data+"/")+"\n"...), 0o600))

	s := bootTestServer(t, env)
	st := s.Scripts.TalkActions.Interface().State()
	must(st.DoString("assert(getGlobalStorageValue(88772) == 786)"))
}

// startRun boots, starts Run, and waits for "server Online!".
func startRun(t *testing.T, env *testEnv) (*Server, chan error) {
	t.Helper()
	s, err := Boot(env.opts)
	if err != nil {
		t.Fatalf("Boot: %v\n%s", err, env.out.String())
	}
	observeDatapackScriptCalls(t, s)
	t.Cleanup(s.Close)
	done := make(chan error, 1)
	go func() { done <- s.Run() }()
	env.out.waitFor(t, 0, "server Online!", 30*time.Second)
	return s, done
}

// onQueue runs a task and checks that it ran on the owner goroutine.
func onQueue(t *testing.T, s *Server) {
	t.Helper()
	ran := make(chan bool, 1)
	if !s.Queue.Post(func() { ran <- s.Queue.OnQueue() }) {
		t.Fatal("queue rejected task")
	}
	select {
	case on := <-ran:
		if !on {
			t.Error("task ran outside the queue goroutine")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("task did not run")
	}
}

func TestBootReturnsStartupErrorOnInvalidWorldTypeOrMap(t *testing.T) {
	cases := []struct {
		name  string
		extra string
		want  string
	}{
		{"world type", "worldType = \"nonsense\"\n", "Unknown world type: nonsense"},
		{"missing map", "mapName = \"nao-existe.otbm\"\n", "Set mapName to a map in world/ or under dataDirectory/world/."},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			env := newReservedEnv(t, c.extra)
			s, err := Boot(env.opts)
			if err == nil {
				s.Close()
				t.Fatal("Boot should fail.")
			}
			if _, ok := err.(*StartupError); !ok {
				t.Errorf("error = %T", err)
			}
			if out := env.out.String(); !strings.Contains(out, c.want) {
				t.Errorf("console without %q:\n%s", c.want, out)
			}
		})
	}
}

func TestBootReportsConfigAndDatabaseStartupErrors(t *testing.T) {
	root := refRoot(t)
	t.Chdir(root)
	t.Run("missing config", func(t *testing.T) {
		out := &syncBuf{}
		_, err := Boot(Options{Overrides: config.Overrides{ConfigFile: filepath.Join(t.TempDir(), "nope.lua")}, Stdout: out, ForceLoopback: true})
		if err == nil || !strings.Contains(out.String(), "> ERROR: Unable to load ") {
			t.Errorf("err=%v\n%s", err, out.String())
		}
	})
	t.Run("missing SQLite database", func(t *testing.T) {
		env := newReservedEnv(t, "sqlFile = "+strconv.Quote(filepath.Join(t.TempDir(), "missing.s3db"))+"\n")
		_, err := Boot(env.opts)
		if err == nil || !strings.Contains(env.out.String(), "> ERROR: Could not open the database. SQLite sqlFile") || !strings.Contains(env.out.String(), "--init-sqlite=") {
			t.Errorf("err=%v\n%s", err, env.out.String())
		}
	})
	t.Run("unknown SQL type", func(t *testing.T) {
		env := newReservedEnv(t, "sqlType = \"oracle\"\n")
		_, err := Boot(env.opts)
		if err == nil || !strings.Contains(env.out.String(), "> ERROR: Could not open the database. Set sqlType") {
			t.Errorf("err=%v\n%s", err, env.out.String())
		}
	})
}

// evClient records world.GameClient output from the live boot fixture.
type evClient struct {
	mu               sync.Mutex
	ev               []string
	admission        chan struct{}
	admissionOnce    sync.Once
	own              uint32
	beforePoff       func()
	beforeDisconnect func()
}

func (c *evClient) rec(f string, a ...any) {
	c.mu.Lock()
	c.ev = append(c.ev, fmt.Sprintf(f, a...))
	c.mu.Unlock()
}

func (c *evClient) events() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.ev...)
}

func (c *evClient) has(sub string) bool {
	for _, e := range c.events() {
		if strings.Contains(e, sub) {
			return true
		}
	}
	return false
}

func (c *evClient) finishAdmission() {
	if c.admission != nil {
		c.admissionOnce.Do(func() { close(c.admission) })
	}
}

func (c *evClient) waitAdmission(t *testing.T) {
	t.Helper()
	select {
	case <-c.admission:
	case <-time.After(2 * time.Second):
		t.Fatal("player admission did not finish")
	}
}

func (c *evClient) Accept(id uint32, am bool) {
	c.own = id
	c.rec("accept:%v", am)
	c.finishAdmission()
}

func (c *evClient) DisconnectClient(code uint8, text string) {
	c.rec("disconnectClient:%#x:%s", code, text)
	c.finishAdmission()
}
func (c *evClient) Disconnect() {
	if c.beforeDisconnect != nil {
		c.beforeDisconnect()
	}
	c.rec("disconnect")
}

func (c *evClient) SendAddCreature(cr *world.Creature, p position.Position, st uint32) {
	c.rec("add:%s@%d,%d,%d", cr.Name(), p.X, p.Y, p.Z)
}

func (c *evClient) SendRemoveCreature(cr *world.Creature, p position.Position, st uint32) {
	c.rec("remove:%s", cr.Name())
}

func (c *evClient) SendMoveCreature(*world.Creature, *world.Tile, position.Position, uint32, *world.Tile, position.Position, uint32, bool) {
}

func (c *evClient) SendCreatureTurn(*world.Creature, int16) {}

func (c *evClient) SendCreatureSay(cr *world.Creature, t enums.SpeakClasses, text string, p *position.Position) {
	c.rec("say:%s:%s", cr.Name(), text)
}

func (c *evClient) SendCreatureLight(*world.Creature) {}

func (c *evClient) SendChangeSpeed(*world.Creature, uint32) {}

func (c *evClient) SendMagicEffect(p position.Position, e uint8) {
	if e == uint8(enums.MAGIC_EFFECT_POFF) && c.beforePoff != nil {
		c.beforePoff()
	}
	c.rec("effect:%d", e)
}

func (c *evClient) SendWorldLight(enums.LightInfo) {}

func (c *evClient) SendAddTileItem(*world.Tile, position.Position, uint32, *world.Item) {}

func (c *evClient) SendUpdateTileItem(*world.Tile, position.Position, uint32, *world.Item) {
}

func (c *evClient) SendRemoveTileItem(*world.Tile, position.Position, uint32) {}

func (c *evClient) SendAddInventoryItem(s world.Slot, it *world.Item) {
	c.rec("addinv:%d:%d", s, it.ID)
}

func (c *evClient) SendUpdateInventoryItem(world.Slot, *world.Item) {}

func (c *evClient) SendRemoveInventoryItem(world.Slot) {}

func (c *evClient) SendStats() {}

func (c *evClient) SendSkills() {}

func (c *evClient) SendIcons(int32) {}

func (c *evClient) SendTextMessage(cl enums.MessageClasses, text string) {
	c.rec("text:%#x:%s", int32(cl), text)
}

func (c *evClient) SendCancel(text string) { c.rec("cancel:%s", text) }

func (c *evClient) SendCancelWalk() {}

func (c *evClient) SendVIP(uint32, string, bool) {}

func (c *evClient) SendPing() {}

func (c *evClient) SendOutfitWindow() { c.rec("outfitwindow") }

func (c *evClient) SendCancelTarget() { c.rec("cancelTarget") }

func (c *evClient) SendAnimatedText(p position.Position, color uint8, text string) {
	c.rec("animated:%v:%d:%s", p, color, text)
}

func (c *evClient) SendCreatureHealth(creature *world.Creature) {
	c.rec("health:%d", creature.ID())
}

func (c *evClient) SendCreatureSkull(creature *world.Creature) {
	c.rec("skull:%d", creature.ID())
}

func (c *evClient) SendCreatureSquare(creature *world.Creature, color uint8) {
	c.rec("square:%d:%d", creature.ID(), color)
}

func (c *evClient) SendDistanceShoot(from, to position.Position, effect uint8) {
	c.rec("distance:%v:%v:%d", from, to, effect)
}

func (c *evClient) SendCreatureOutfit(creature *world.Creature, outfit enums.Outfit) {
	c.rec("outfit:%d", creature.ID())
}

func (c *evClient) SendUpdateTile(t *world.Tile, p position.Position) { c.rec("updatetile:%v", p) }

func (c *evClient) SendContainer(cid uint8, container *world.Item, hasParent bool) {
	c.rec("container:%d:%v", cid, hasParent)
}

func (c *evClient) SendCloseContainer(cid uint8) { c.rec("closecontainer:%d", cid) }

func (c *evClient) SendAddContainerItem(cid uint8, it *world.Item) { c.rec("addcontaineritem:%d", cid) }

func (c *evClient) SendUpdateContainerItem(cid, slot uint8, it *world.Item) {
	c.rec("updatecontaineritem:%d:%d", cid, slot)
}

func (c *evClient) SendRemoveContainerItem(cid, slot uint8) {
	c.rec("removecontaineritem:%d:%d", cid, slot)
}

func (c *evClient) SendReLoginWindow() { c.rec("relogin") }

func (c *evClient) SendFYIBox(text string) { c.rec("fyi:%s", text) }

func (c *evClient) SendToChannel(cr *world.Creature, t enums.SpeakClasses, text string, ch uint16, rvrTime uint32) {
	c.rec("tochannel:%d:%d", ch, t)
}

func (c *evClient) SendChannelMessage(author, text string, t enums.SpeakClasses, ch uint16) {
	c.rec("channelmessage:%d:%d", ch, t)
}

func (c *evClient) SendChannelsDialog(list []world.ChannelEntry) { c.rec("channels:%d", len(list)) }

func (c *evClient) SendChannel(id uint16, name string) { c.rec("channel:%d", id) }

func (c *evClient) SendOpenPrivateChannel(name string) { c.rec("openprivate:%s", name) }

func (c *evClient) SendRuleViolationsChannel(ch uint16, open []world.RuleViolationEntry) {
	c.rec("ruleviolations:%d:%d", ch, len(open))
}

func (c *evClient) SendRemoveReport(name string) { c.rec("removereport:%s", name) }

func (c *evClient) SendRuleViolationCancel(name string) { c.rec("rvrcancel:%s", name) }

func (c *evClient) SendLockRuleViolation() { c.rec("lockrvr") }

func (c *evClient) SendCreatePrivateChannel(id uint16, name string) {
	c.rec("createprivate:%d", id)
}

func (c *evClient) SendClosePrivate(id uint16) { c.rec("closeprivate:%d", id) }

func (c *evClient) SendTextWindow(windowTextID uint32, it *world.Item, maxLen uint16, canWrite bool) {
	c.rec("textwindow:%d", windowTextID)
}

func (c *evClient) SendTextWindowRaw(windowTextID uint32, itemID uint16, text string) {
	c.rec("textwindowraw:%d:%d", windowTextID, itemID)
}

func (c *evClient) SendHouseWindow(windowTextID uint32, text string) {
	c.rec("housewindow:%d", windowTextID)
}

func (c *evClient) SendCreatureEmblem(cr *world.Creature, pos position.Position, stackpos uint32) {
	c.rec("emblem:%d", cr.ID())
}

func (c *evClient) SendShop(offers []world.ShopOffer) { c.rec("shop:%d", len(offers)) }

func (c *evClient) SendGoods(money uint32, goods []world.ShopGoods) {
	c.rec("goods:%d:%d", money, len(goods))
}

func (c *evClient) SendCloseShop() { c.rec("closeshop") }

func (c *evClient) SendTradeItem(name string, offer []*world.Item, ack bool) {
	c.rec("trade:%s:%d:%v", name, len(offer), ack)
}

func (c *evClient) SendCloseTrade() { c.rec("closetrade") }

func (c *evClient) SendWaitingList(slot uint32, retry uint8) { c.rec("waitlist:%d:%d", slot, retry) }

func (c *evClient) AcceptViewer(ownerID uint32) { c.rec("viewer:%d", ownerID) }

func (c *evClient) SendViewerSay(owner *world.Player, name string, class enums.SpeakClasses, text string, ch uint16) {
	var ownerID uint32
	if owner != nil {
		ownerID = owner.ID()
	}
	c.rec("viewersay:%d:%s:%d:%s:%d", ownerID, name, class, text, ch)
}

func (c *evClient) SendCreatureShield(cr *world.Creature) { c.rec("shield:%d", cr.ID()) }

func (c *evClient) SendCreatureImpassable(cr *world.Creature) { c.rec("impassable:%d", cr.ID()) }

func (c *evClient) SendVIPLogIn(guid uint32) { c.rec("viplogin:%d", guid) }

func (c *evClient) SendVIPLogOut(guid uint32) { c.rec("viplogout:%d", guid) }

func (c *evClient) SendQuestLog(quests []world.QuestEntry) { c.rec("questlog:%d", len(quests)) }

func (c *evClient) SendQuestLine(questID uint16, missions []world.QuestMission) {
	c.rec("questline:%d:%d", questID, len(missions))
}

var _ world.GameClient = (*evClient)(nil)

func seedAlice(t *testing.T, d *sql.DB) {
	t.Helper()
	exec := func(q string, a ...any) {
		t.Helper()
		if _, err := d.Exec(q, a...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	today := time.Now().Unix() / 86400
	exec(`INSERT INTO accounts (id, name, password, premdays, lastday, group_id) VALUES (10, 'tester', 'pw', 30, ?, 1)`, today)
	exec(`INSERT INTO players (id, name, world_id, group_id, account_id, level, vocation, health, healthmax, experience,
		looktype, town_id, posx, posy, posz, conditions, cap, sex, rank_id, mana, manamax, maglevel)
		VALUES (11, 'Alice', 0, 1, 10, 20, 4, 300, 400, 5000, 128, 1, 0, 0, 0, X'', 500, 1, 0, 50, 60, 2)`)
}

func dialAlice(t *testing.T, s *Server, port int) *testclient.Game {
	t.Helper()
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	client, err := testclient.DialGame(addr, testclient.GameParams{
		Account: "tester", Password: "pw", Character: "Alice", Timeout: 3 * time.Second,
		Items: func(cid uint16) testclient.ItemKind {
			it := s.Items.ByClientID(int32(cid))
			return testclient.ItemKind{
				HasCount: it.Stackable || it.IsSplash() || it.IsFluidContainer(),
				Ground:   it.IsGroundTile(), OnTop: it.AlwaysOnTop,
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	if _, err := client.WaitOp(0x0A, 3*time.Second); err != nil {
		t.Fatalf("login frame: %v", err)
	}
	return client
}
