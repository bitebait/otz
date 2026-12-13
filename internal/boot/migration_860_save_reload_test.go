// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/otbm"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/testclient"
	"github.com/bitebait/otz/internal/world"
	"github.com/go-sql-driver/mysql"
)

const migrationBootOwner = "Aster Wayfarer"

var migrationBootHouse = position.Position{X: 101, Y: 100, Z: 7}

var migrationBootEquipment = []struct {
	slot world.Slot
	id   uint16
}{
	{world.SLOT_HEAD, 2461}, {world.SLOT_NECKLACE, 2173}, {world.SLOT_ARMOR, 2467},
	{world.SLOT_RIGHT, 2383}, {world.SLOT_LEFT, 2510}, {world.SLOT_LEGS, 2649},
	{world.SLOT_FEET, 2643}, {world.SLOT_RING, 2167}, {world.SLOT_AMMO, 2544},
}

func TestMigration860BootSaveReload(t *testing.T) {
	fixture := filepath.Join("..", "persist", "testdata", "migration860")
	binaryPath, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	databases := []struct {
		name, engine, schema string
	}{
		{name: "sqlite", engine: "sqlite", schema: "schema-sqlite.sql"},
		{name: "mysql", engine: "mysql", schema: "schema-mysql.sql"},
		{name: "mariadb", engine: "mariadb", schema: "schema-mysql.sql"},
	}
	formats := []struct {
		name, storage, fixture string
	}{
		{name: "binary", storage: "binary", fixture: "house-binary.sql"},
		{name: "relational", storage: "relational", fixture: "house-relational.sql"},
	}
	for _, database := range databases {
		t.Run(database.name, func(t *testing.T) {
			for _, format := range formats {
				t.Run(format.name, func(t *testing.T) {
					root := t.TempDir()
					conn, configText := migrationBootDatabase(t, database.engine, root)
					for _, file := range []string{database.schema, "world.sql", format.fixture} {
						migrationBootImport(t, conn, database.engine, filepath.Join(fixture, file))
					}
					for i, item := range migrationBootEquipment {
						if _, err := conn.ExecContext(t.Context(),
							"INSERT INTO player_items (player_id, pid, sid, itemtype, count, attributes) VALUES (100, ?, ?, ?, 1, X'')",
							item.slot, 120+i, item.id); err != nil {
							t.Fatalf("equip migration player: %v", err)
						}
					}
					if err := conn.Close(); err != nil {
						t.Fatal(err)
					}
					migrationBootFixture(t, root, configText, format.storage)
					for _, phase := range []string{"save", "reload"} {
						ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
						cmd := exec.CommandContext(ctx, binaryPath, "-test.run=^TestMigration860BootChild$", "-test.v")
						cmd.Dir = root
						cmd.Env = append(os.Environ(), "OTZ_TEST_MIGRATION_PHASE="+phase, "OTZ_TEST_MIGRATION_FORMAT="+format.storage)
						output, err := cmd.CombinedOutput()
						cancel()
						if err != nil {
							t.Fatalf("%s process: %v\n%s", phase, err, output)
						}
						t.Logf("%s process:\n%s", phase, output)
					}
				})
			}
		})
	}
}

func migrationBootDatabase(t *testing.T, engine, root string) (*sql.DB, string) {
	t.Helper()
	if engine == "sqlite" {
		path := filepath.Join(root, "migration.sqlite")
		d, err := sql.Open("sqlite", path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = d.Close() })
		var version string
		if err := d.QueryRowContext(t.Context(), "SELECT sqlite_version()").Scan(&version); err != nil {
			t.Fatal(err)
		}
		t.Logf("engine=%s version=%s", engine, version)
		return d, fmt.Sprintf("sqlType = 'sqlite'\nsqlFile = %q\n", path)
	}
	key := "TFS3777_MIGRATION_" + strings.ToUpper(engine) + "_TEST"
	spec := os.Getenv(key)
	if spec == "" {
		key = "TFS3777_MYSQL_TEST"
		spec = os.Getenv(key)
	}
	if spec == "" {
		t.Skip("TFS3777_MYSQL_TEST is unset; a disposable MySQL or MariaDB server is required")
	}
	at, slash := strings.LastIndex(spec, "@"), strings.LastIndex(spec, "/")
	if at < 0 || slash <= at {
		t.Fatalf("%s invalid; use user:password@host:port/database", key)
	}
	user, password, _ := strings.Cut(spec[:at], ":")
	address := spec[at+1 : slash]
	host, rawPort, err := net.SplitHostPort(address)
	if err != nil && net.ParseIP(address).IsLoopback() {
		host, rawPort = address, "3306"
	}
	if !net.ParseIP(host).IsLoopback() {
		t.Fatalf("%s requires a TCP loopback address", key)
	}
	port, err := strconv.ParseUint(rawPort, 10, 16)
	if err != nil || port == 0 {
		t.Fatalf("%s requires a valid TCP port", key)
	}
	mc := mysql.NewConfig()
	mc.User, mc.Passwd, mc.Net, mc.Addr = user, password, "tcp", net.JoinHostPort(host, rawPort)
	admin, err := sql.Open("mysql", mc.FormatDSN())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Close() })
	var version, mode string
	if err := admin.QueryRowContext(t.Context(), "SELECT VERSION(), @@SESSION.sql_mode").Scan(&version, &mode); err != nil {
		t.Fatal(err)
	}
	maria := strings.Contains(strings.ToLower(version), "mariadb")
	strict := slices.Contains(strings.Split(mode, ","), "STRICT_TRANS_TABLES") || slices.Contains(strings.Split(mode, ","), "STRICT_ALL_TABLES")
	if engine == "mysql" && (maria || !strings.HasPrefix(version, "8.") || !strict) ||
		engine == "mariadb" && (!maria || !strings.HasPrefix(version, "11.")) {
		t.Fatalf("engine=%s version=%s sql_mode=%s", engine, version, mode)
	}
	t.Logf("engine=%s version=%s sql_mode=%s", engine, version, mode)
	schema := "otz_boot_migration_" + strings.ToLower(rand.Text())
	if _, err := admin.ExecContext(t.Context(), "CREATE DATABASE "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, err := admin.ExecContext(ctx, "DROP DATABASE "+schema); err != nil {
			t.Errorf("drop migration database: %v", err)
		}
	})
	mc.DBName = schema
	d, err := sql.Open("mysql", mc.FormatDSN())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	return d, fmt.Sprintf("sqlType = 'mysql'\nsqlHost = %q\nsqlPort = %d\nsqlUser = %q\nsqlPass = %q\nsqlDatabase = %q\n",
		host, port, mc.User, mc.Passwd, schema)
}

func migrationBootImport(t *testing.T, conn *sql.DB, engine, path string) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if engine == "sqlite" {
		if _, err := conn.ExecContext(t.Context(), string(raw)); err != nil {
			t.Fatalf("import %s: %v", filepath.Base(path), err)
		}
		return
	}
	delimiter := ";"
	var statement strings.Builder
	for line := range strings.SplitSeq(string(raw), "\n") {
		if next, ok := strings.CutPrefix(strings.TrimSpace(line), "DELIMITER "); ok {
			delimiter = next
			continue
		}
		line, end := strings.CutSuffix(strings.TrimRight(line, " \t\r"), delimiter)
		statement.WriteString(line)
		statement.WriteByte('\n')
		if end {
			if _, err := conn.ExecContext(t.Context(), statement.String()); err != nil {
				t.Fatalf("import %s: %v", filepath.Base(path), err)
			}
			statement.Reset()
		}
	}
	if strings.TrimSpace(statement.String()) != "" {
		t.Fatalf("unfinished statement in %s", filepath.Base(path))
	}
}

func migrationBootFixture(t *testing.T, root, dbConfig, format string) {
	t.Helper()
	if err := os.CopyFS(root, os.DirFS("testdata/world_save_metrics")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "mods"), 0o700); err != nil {
		t.Fatal(err)
	}
	write := func(path string, data []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(path)), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	itemFixture := filepath.Join("testdata", "migration_boot")
	raw, err := os.ReadFile(filepath.Join(itemFixture, "items.otb.hex"))
	if err != nil {
		t.Fatal(err)
	}
	otb, err := hex.DecodeString(strings.Join(strings.Fields(string(raw)), ""))
	if err != nil {
		t.Fatalf("decode migration items: %v", err)
	}
	write("data/items/items.otb", otb)
	for _, name := range []string{"items.xml", "randomization.xml"} {
		xml, err := os.ReadFile(filepath.Join(itemFixture, name))
		if err != nil {
			t.Fatal(err)
		}
		write("data/items/"+name, xml)
	}
	write("data/XML/groups.xml", []byte(`<groups><group id="1" name="Player"/></groups>`))
	write("data/world/fixture.otbm", migrationBootMap())
	write("data/world/fixture.otbm-house.xml", []byte(`<houses><house houseid="1" name="Wayfarer Cottage" townid="1" entryx="100" entryy="100" entryz="7"/></houses>`))
	write("data/monster/monsters.xml", []byte(`<monsters><monster name="Migration rat" file="migration-rat.xml"/></monsters>`))
	write("data/monster/migration-rat.xml", []byte(`<monster name="Migration rat" nameDescription="a migration rat" race="blood" experience="0" speed="0">
		<health now="10" max="10"/><look type="21" corpse="1987"/>
		<loot><item id="2148" countmax="15" chance="100000"/><item id="2376" chance="100000"/></loot>
	</monster>`))
	write("config.lua", []byte(dbConfig+fmt.Sprintf(`
ip = "127.0.0.1"
mapName = "fixture.otbm"
serverName = "Migration fixture"
houseDataStorage = %q
encryptionType = "plain"
autoLootEnabled = true
autoLootMoneyIds = "2148"
loginProtectionPeriod = 0
randomizeTiles = false
startupDatabaseOptimization = false
globalSaveEnabled = false
saveGlobalStorage = true
`, format)))
}

func migrationBootMap() []byte {
	node := func(kind byte, props, children []byte) []byte {
		data := []byte{0xfe, kind}
		for _, b := range props {
			if b >= 0xfd {
				data = append(data, 0xfd)
			}
			data = append(data, b)
		}
		return append(append(data, children...), 0xff)
	}
	const ground uint16 = 351
	var area []byte
	for y := byte(100); y < 103; y++ {
		for x := byte(100); x < 103; x++ {
			kind, properties := byte(otbm.NodeTile), []byte{x, y}
			if x == 101 && y == 100 {
				kind, properties = otbm.NodeHouseTile, binary.LittleEndian.AppendUint32(properties, 1)
			}
			properties = binary.LittleEndian.AppendUint16(append(properties, otbm.AttrItem), ground)
			area = append(area, node(kind, properties, nil)...)
		}
	}
	town := binary.LittleEndian.AppendUint32(nil, 1)
	town = append(town, 4, 0, 'T', 'o', 'w', 'n', 100, 0, 100, 0, 7)
	mapNodes := append(node(otbm.NodeTileArea, []byte{0, 0, 0, 0, 7}, area),
		node(otbm.NodeTowns, nil, node(otbm.NodeTown, town, nil))...)
	mapProps := append([]byte{otbm.AttrExtHouseFile, 22, 0}, "fixture.otbm-house.xml"...)
	mapProps = append(mapProps, append([]byte{otbm.AttrExtSpawnFile, 22, 0}, "fixture.otbm-spawn.xml"...)...)
	header := []byte{3, 0, 0, 0, 128, 0, 128, 0, 3, 0, 0, 0, 20, 0, 0, 0}
	return append(make([]byte, 4), node(otbm.NodeRootV2, header, node(otbm.NodeMapData, mapProps, mapNodes))...)
}

type migrationSaveObservation struct {
	batch  persist.WorldSaveBatch
	result persist.WorldSaveResult
}

type migrationBootWriter struct {
	persist.WorldSaveWriter
	persist.SessionWriteExecutor
	saves chan migrationSaveObservation
}

func (w migrationBootWriter) SaveWorld(ctx context.Context, batch persist.WorldSaveBatch) persist.WorldSaveResult {
	result := w.WorldSaveWriter.SaveWorld(ctx, batch)
	select {
	case w.saves <- migrationSaveObservation{batch, result}:
	default:
	}
	return result
}

func TestMigration860BootChild(t *testing.T) {
	phase := os.Getenv("OTZ_TEST_MIGRATION_PHASE")
	if phase == "" {
		return
	}
	format := os.Getenv("OTZ_TEST_MIGRATION_FORMAT")
	var out syncBuf
	var gameAddr string
	s, err := Boot(Options{
		Overrides: config.Overrides{ConfigFile: "config.lua", NoScript: true},
		Stdout:    &out, ForceLoopback: true,
		listen: func(addr netip.AddrPort) (net.Listener, error) {
			l, err := net.Listen("tcp4", "127.0.0.1:0")
			if err == nil && addr.Port() == 7172 {
				gameAddr = l.Addr().String()
			}
			return l, err
		},
	})
	if err != nil {
		t.Fatalf("boot: %v\n%s", err, out.String())
	}
	t.Cleanup(s.Close)
	saves := make(chan migrationSaveObservation, 1)
	var writerOK bool
	s.Game.WrapWorldSaveWriter(func(w persist.WorldSaveWriter) persist.WorldSaveWriter {
		executor, ok := w.(persist.SessionWriteExecutor)
		writerOK = ok
		return migrationBootWriter{w, executor, saves}
	})
	if !writerOK {
		t.Fatal("world writer does not support session writes")
	}
	done := make(chan error, 1)
	go func() { done <- s.Run() }()
	stop := stopTestRun(t, s, done)
	out.waitFor(t, 0, "server Online!", 15*time.Second)
	if gameAddr == "" {
		t.Fatal("game listener not started")
	}
	c, err := testclient.DialGame(gameAddr, testclient.GameParams{
		Account: "wayfarers", Password: "fixture", Character: migrationBootOwner, Timeout: 4 * time.Second,
		Items: func(cid uint16) testclient.ItemKind {
			it := s.Items.ByClientID(int32(cid))
			return testclient.ItemKind{HasCount: it.Stackable || it.IsSplash() || it.IsFluidContainer(), Ground: it.IsGroundTile(), OnTop: it.AlwaysOnTop}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	if _, err := c.WaitOp(0x64, 4*time.Second); err != nil {
		t.Fatalf("login map: %v\n%s", err, out.String())
	}

	switch phase {
	case "save":
		migrationBootAssertLive(t, s, 90, 410, "41")
		migrationBootAssertSQL(t, s, 90, 410, "41")
		migrationBootLoot(t, s, c, position.Position{X: 100, Y: 101, Z: 7}, false, 15)
		migrationBootLoot(t, s, c, position.Position{X: 101, Y: 101, Z: 7}, true, 5)
		migrationBootQueue(t, s, func() error {
			p := s.Game.PlayerByName(migrationBootOwner)
			p.SetBalance(415)
			if !p.SetStorage(45000, "42") {
				return fmt.Errorf("set player storage")
			}
			s.Game.SaveServerNow(false)
			return nil
		})
		select {
		case observed := <-saves:
			migrationBootAssertCommit(t, s, format, observed)
		default:
			t.Fatal("explicit full save did not use the writer")
		}
		migrationBootAssertLive(t, s, 100, 415, "42")
		migrationBootAssertSQL(t, s, 100, 415, "42")
	case "reload":
		migrationBootAssertLive(t, s, 100, 415, "42")
		migrationBootAssertSQL(t, s, 100, 415, "42")
	default:
		t.Fatalf("unknown migration phase %q", phase)
	}
	t.Logf("verified %s in fresh process with %s house storage", phase, format)
	stop()
}

func migrationBootQueue(t *testing.T, s *Server, work func() error) {
	t.Helper()
	done := make(chan error, 1)
	if !s.Queue.Post(func() { done <- work() }) {
		t.Fatal("queue rejected migration task")
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("migration task did not finish")
	}
}

func migrationBootLoot(t *testing.T, s *Server, client *testclient.Game, target position.Position, auto bool, remaining uint16) {
	t.Helper()
	var monsterID uint32
	migrationBootQueue(t, s, func() error {
		g := s.Game
		p := g.PlayerByName(migrationBootOwner)
		if enabled, _, ok := g.AutoLootGet(p.ID()); !ok || enabled {
			return fmt.Errorf("AutoLoot was not disabled before user opt-in")
		}
		if auto && !g.AutoLootSetEnabled(p.ID(), true) {
			return fmt.Errorf("enable AutoLoot")
		}
		g.MonsterRandom = func(lo, hi int32) int32 {
			if lo == 0 && hi == 100000 {
				return 14
			}
			return lo
		}
		id, status := g.CreateMonster("Migration rat", target, false, false)
		if status != world.MonsterPlaced {
			return fmt.Errorf("place migration monster: %v", status)
		}
		if !g.CombatHealth(p.ID(), id, -100, -100, world.CombatParams{Type: enums.COMBAT_PHYSICALDAMAGE, Aggressive: true}) {
			return fmt.Errorf("kill migration monster")
		}
		monsterID = id
		if monster := g.CreatureByID(id); monster != nil && monster.Health() != 0 {
			return fmt.Errorf("migration monster still has %d health", monster.Health())
		}
		return nil
	})
	if _, err := client.Wait(func(event testclient.Event) bool {
		return event.Op == 0x6C && event.ID == monsterID && event.Pos == target
	}, 10*time.Second); err != nil {
		t.Fatalf("migration monster death was not processed: %v", err)
	}
	migrationBootQueue(t, s, func() error {
		if s.Game.CreatureByID(monsterID) != nil {
			return fmt.Errorf("migration monster %d was not removed", monsterID)
		}
		for _, corpse := range s.Game.Map.TileAt(target).Items() {
			if corpse.ID != 1987 {
				continue
			}
			items := corpse.Contents()
			var gold, swords uint16
			for _, item := range items {
				switch item.ID {
				case 2148:
					gold += item.ItemCount()
				case 2376:
					swords++
				}
			}
			if len(items) == 2 && gold == remaining && swords == 1 {
				return nil
			}
			return fmt.Errorf("AutoLoot=%t corpse items=%d gold=%d swords=%d, want two items and %d gold", auto, len(items), gold, swords, remaining)
		}
		return fmt.Errorf("missing migration corpse")
	})
}

func migrationBootAssertLive(t *testing.T, s *Server, gold uint16, balance uint64, storage string) {
	t.Helper()
	migrationBootQueue(t, s, func() error {
		p := s.Game.PlayerByName(migrationBootOwner)
		if p == nil {
			return fmt.Errorf("migration player is not online")
		}
		for _, want := range migrationBootEquipment {
			if item := p.InventoryItem(want.slot); item == nil || item.ID != want.id {
				return fmt.Errorf("equipment missing from slot %d, want item %d", want.slot, want.id)
			}
		}
		bag := p.InventoryItem(world.SLOT_BACKPACK)
		if bag == nil || bag.ID != 1988 || len(bag.Contents()) != 2 || bag.ContainerCapacity() != 2 {
			return fmt.Errorf("unexpected backpack layout")
		}
		var nested *world.Item
		var sword bool
		for _, item := range bag.Contents() {
			switch item.ID {
			case 1987:
				nested = item
			case 2376:
				sword = true
			}
		}
		if nested == nil || !sword || len(nested.Contents()) != 8 || nested.ContainerCapacity() != 8 {
			return fmt.Errorf("nested bag or sword missing")
		}
		var counts []uint16
		var bagGold uint16
		for _, item := range nested.Contents() {
			switch item.ID {
			case 2148:
				bagGold += item.ItemCount()
			case 2671:
				counts = append(counts, item.ItemCount())
			}
		}
		slices.Sort(counts)
		if bagGold != gold || !slices.Equal(counts, []uint16{1, 2, 3, 4, 5, 6, 7}) {
			return fmt.Errorf("nested bag gold=%d ham=%v, want %d and counts 1–7", bagGold, counts, gold)
		}
		if value, ok := p.Storage(45000); !ok || value != storage || p.Balance() != balance {
			return fmt.Errorf("player balance=%d storage=%q, want %d and %q", p.Balance(), value, balance, storage)
		}
		if enabled, _, ok := s.Game.AutoLootGet(p.ID()); !ok || enabled != (gold == 100) {
			return fmt.Errorf("unexpected persisted AutoLoot state: enabled=%t readable=%t", enabled, ok)
		}
		house := s.Game.HouseByID(1)
		if house == nil || house.Owner() != 100 {
			return fmt.Errorf("house owner was not restored")
		}
		if guest, ok := house.AccessList(256); !ok || guest != "Briar Wayfarer" {
			return fmt.Errorf("house guest list = %q", guest)
		}
		tile := s.Game.Map.TileAt(migrationBootHouse)
		for _, item := range tile.Items() {
			if item.ID != 1987 {
				continue
			}
			var houseGold uint16
			var book bool
			for _, child := range item.Contents() {
				if child.ID == 2148 {
					houseGold += child.ItemCount()
				}
				if child.ID == 1950 && child.Text() == "Keepsake" {
					book = true
				}
			}
			if houseGold == 32 && book && len(item.Contents()) == 2 {
				return nil
			}
			return fmt.Errorf("unexpected house bag gold=%d book=%t", houseGold, book)
		}
		return fmt.Errorf("missing house bag")
	})
}

func migrationBootAssertSQL(t *testing.T, s *Server, gold uint16, balance uint64, storage string) {
	t.Helper()
	store := persist.New(s.DB, persist.Config{})
	record, found, err := store.ReadPlayer(migrationBootOwner, false)
	if err != nil || !found || record.Balance != balance {
		t.Fatalf("persisted player: found=%t balance=%d error=%v", found, record.Balance, err)
	}
	var nestedGold uint16
	for _, bag := range record.Inventory {
		if bag.Slot != int32(world.SLOT_BACKPACK) || bag.ID != 1988 {
			continue
		}
		for _, item := range bag.Items {
			if item.ID == 1987 {
				for _, nested := range item.Items {
					if nested.ID == 2148 {
						nestedGold += nested.Count
					}
				}
			}
		}
	}
	if nestedGold != gold {
		t.Fatalf("persisted nested gold = %d, want %d", nestedGold, gold)
	}
	depots := record.Depots
	if len(depots) != 1 || depots[0].Slot != 1 || depots[0].ID != 2589 || len(depots[0].Items) != 1 {
		t.Fatal("persisted depot locker layout")
	}
	chest := depots[0].Items[0]
	if chest.ID != 2594 || len(chest.Items) != 1 || chest.Items[0].ID != 2148 || chest.Items[0].Count != 12 {
		t.Fatal("persisted depot chest layout")
	}
	globals, ok := store.LoadGlobalStorage()
	if !ok || globals[persist.NumericStorageKey(45001)] != "before save" {
		t.Fatal("persisted global storage was not retained")
	}
	if !slices.Contains(record.Storage, persist.StorageEntry{Key: persist.NumericStorageKey(45000), Value: storage}) {
		t.Fatalf("persisted player storage key 45000 does not contain %q", storage)
	}
	r, err := s.DB.StoreQuery("SELECT owner, paid, warnings, lastwarning FROM houses WHERE world_id = 0 AND id = 1")
	if err != nil || r == nil {
		t.Fatalf("read house metadata: %v", err)
	}
	defer r.Close()
	if r.Int("owner") != 100 || r.Int("paid") != 1700000000 || r.Int("warnings") != 2 || r.Int("lastwarning") != 1690000000 {
		t.Fatal("persisted house owner or rent metadata changed")
	}
}

func migrationBootAssertCommit(t *testing.T, s *Server, format string, observed migrationSaveObservation) {
	t.Helper()
	batch, result := observed.batch, observed.result
	wantFormat := persist.HouseItemsBinary
	if format == "relational" {
		wantFormat = persist.HouseItemsRelational
	}
	if batch.Shallow || batch.HouseItems != wantFormat || result.Outcome != persist.WorldSaveCommitted ||
		result.OperationID == "" || result.Err != nil || result.CleanupErr != nil {
		t.Fatalf("explicit save: shallow=%t format=%v outcome=%s stage=%s error=%v cleanup=%v",
			batch.Shallow, batch.HouseItems, result.Outcome, result.Stage, result.Err, result.CleanupErr)
	}
	r, err := s.DB.StoreQuery("SELECT operation_id FROM world_save_commits WHERE world_id = 0")
	if err != nil || r == nil {
		t.Fatalf("read explicit commit marker: %v", err)
	}
	operationID := r.String("operation_id")
	r.Close()
	if operationID != result.OperationID {
		t.Fatal("explicit save commit marker did not reach SQL")
	}
	if len(batch.Tiles) != 0 || len(batch.TileItems) != 0 || len(batch.HouseBlobs) != 0 {
		t.Fatal("explicit save included flat house item rows")
	}
	if batch.HouseItemUpdates == nil || len(batch.HouseItemUpdates.Houses) != 1 {
		t.Fatal("explicit save must contain one house item update")
	}
	update := batch.HouseItemUpdates.Houses[0]
	if update.ID != 1 || update.Items.Format != wantFormat {
		t.Fatalf("explicit save house item update: house=%d format=%v", update.ID, update.Items.Format)
	}
	store := persist.New(s.DB, persist.Config{})
	if wantFormat == persist.HouseItemsBinary {
		blobs, found, err := store.ReadHouseData(0)
		if err != nil || !found || len(blobs) != 1 || len(update.Items.HouseBlobs) != 1 || blobs[0].HouseID != 1 ||
			update.Items.HouseBlobs[0].HouseID != 1 || !bytes.Equal(blobs[0].Data, update.Items.HouseBlobs[0].Data) {
			t.Fatalf("persisted binary house items differ from the full save: %v", err)
		}
		return
	}
	snapshot, found, err := store.ReadHouseTileItems(0, 1)
	if err != nil || !found || len(snapshot.Tiles) != 1 || snapshot.Tiles[0].Pos != migrationBootHouse ||
		snapshot.Tiles[0].HouseID != 1 {
		t.Fatalf("persisted relational house tile: found=%t error=%v", found, err)
	}
	if len(update.Items.Tiles) != 1 || update.Items.Tiles[0].Pos != migrationBootHouse || update.Items.Tiles[0].HouseID != 1 {
		t.Fatalf("explicit save has unexpected relational house tiles: %+v", update.Items.Tiles)
	}
	sqlTile, batchTile := snapshot.Tiles[0], update.Items.Tiles[0]
	rows := snapshot.Items[sqlTile.ID]
	if len(rows) != 3 {
		t.Fatalf("persisted relational house has %d rows, want three", len(rows))
	}
	if len(update.Items.TileItems) != len(rows) || len(snapshot.Items) != 1 {
		t.Fatalf("relational house rows: SQL spans %d tiles, batch has %d rows, want three rows on one tile",
			len(snapshot.Items), len(update.Items.TileItems))
	}
	bySID := make(map[int32]persist.TileItemRow, len(rows))
	for _, row := range rows {
		if _, duplicate := bySID[row.SID]; duplicate || row.TileID != sqlTile.ID {
			t.Fatalf("invalid persisted house row: tile=%d sid=%d", row.TileID, row.SID)
		}
		bySID[row.SID] = row
	}
	for _, want := range update.Items.TileItems {
		row, found := bySID[want.SID]
		if !found || want.TileID != batchTile.ID || row.PID != want.PID || row.ItemType != want.ItemType ||
			row.Count != want.Count || !bytes.Equal(row.Attrs, want.Attrs) {
			t.Fatalf("persisted house row differs from the full save: sid=%d item=%d", want.SID, want.ItemType)
		}
		delete(bySID, want.SID)
	}
}
