// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"fmt"
	"log/slog"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/db"
)

// New creates a store that borrows scopes. Boot owns closing the database.
func New(d db.Source, c Config) *store {
	return newStore(d, c, detectSchema(d, c))
}

// NewSQLiteStores keeps network queries independent of the dispatcher's Lua transaction.
func NewSQLiteStores(d db.Source, session db.Session, c Config) (network, world *store) {
	schema := detectSchema(d, c)
	root := newStore(d, c, schema)
	root.uncachedName = true // Network name lookups must see dispatcher renames.
	return root, newStore(session, c, schema)
}

type scopedDB interface {
	db.DB
	NewScope() db.Scope
}

func newStore(d scopedDB, c Config, schema storeSchema) *store {
	if c.Logger == nil {
		c.Logger = slog.Default()
	}
	return &store{db: d, cfg: c, log: c.Logger, schema: schema,
		nameCache: nameCache{
			names:   map[uint32]string{},
			guids:   map[string]guidCacheEntry{},
			missing: map[string]nameMiss{},
		}}
}

// Only the name/GUID cache is mutable. mu protects it.
type store struct {
	db           scopedDB
	cfg          Config
	log          *slog.Logger
	schema       storeSchema
	uncachedName bool

	nameChange sync.RWMutex
	nameCache
}

type nameCache struct {
	mu      sync.Mutex
	names   map[uint32]string
	guids   map[string]guidCacheEntry // Lookups match the original strcasecmp.
	missing map[string]nameMiss
}

type guidCacheEntry struct {
	name string
	guid uint32
}

const (
	nameMissTTL = 10 * time.Second
	nameMissMax = 4096
)

type nameMiss struct {
	expiresAt int64
	spelling  string
}

func (entry nameMiss) expired(now int64) bool {
	remaining := entry.expiresAt - now
	return remaining <= 0 || remaining > nameMissTTL.Milliseconds()
}

func (s *store) now() time.Time { return s.cfg.now() }

func (s *store) inTransaction() bool {
	session, ok := s.db.(db.Session)
	return ok && session.InTransaction()
}

func (c Config) now() time.Time {
	if c.Clock != nil {
		return c.Clock()
	}
	return time.Now()
}

// Read reloadable config keys on every use. WorldID stays fixed after boot.
func (s *store) conf() Config { return s.cfg.current() }

func (c Config) current() Config {
	if c.Holder == nil {
		return c
	}
	g := c.Holder.Load()
	c.StoreDirection = g.Bool(config.StoreDirection)
	c.UseBlackSkull = g.Bool(config.UseBlackSkull)
	c.Blessings = g.Bool(config.Blessings)
	c.BlessingOnlyPremium = g.Bool(config.BlessingOnlyPremium)
	c.FreePremium = g.Bool(config.FreePremium)
	c.IngameGuildManagement = g.Bool(config.IngameGuildManagement)
	c.VIPListPerPlayer = g.Bool(config.ViplistPerPlayer)
	c.VIPDefaultLimit = g.Number(config.ViplistDefaultLimit)
	c.VIPDefaultPremiumLimit = g.Number(config.ViplistDefaultPremiumLimit)
	c.AllowClones = g.Number(config.AllowClones)
	c.BlackSkullDeathHealth = g.Number(config.BlackSkullDeathHealth)
	c.BlackSkullDeathMana = g.Number(config.BlackSkullDeathMana)
	return c
}

func (s *store) worldID() string { return strconv.FormatInt(int64(s.cfg.WorldID), 10) }

func (s *store) canCacheNames() bool {
	return !s.uncachedName && !s.inTransaction()
}

func (s *store) cacheNameGUID(guid uint32, name string) {
	if !s.canCacheNames() {
		return
	}
	s.mu.Lock()
	key := asciiLower(name)
	s.names[guid] = name
	s.guids[key] = guidCacheEntry{name: name, guid: guid}
	delete(s.missing, key)
	s.mu.Unlock()
}

func (s *store) cacheLocalGUID(guid uint32, name string) {
	if !s.canCacheNames() {
		return
	}
	s.mu.Lock()
	key := asciiLower(name)
	s.guids[key] = guidCacheEntry{name: name, guid: guid}
	delete(s.missing, key)
	s.mu.Unlock()
}

func (s *store) evictNameGUIDLocked(guid uint32, name string) {
	for _, n := range [...]string{name, s.names[guid]} {
		key := asciiLower(n)
		if entry, ok := s.guids[key]; ok && entry.guid == guid {
			delete(s.guids, key)
		}
	}
	delete(s.names, guid)
}

func (s *store) cachedName(guid uint32) (string, bool) {
	s.mu.Lock()
	n, ok := s.names[guid]
	s.mu.Unlock()
	return n, ok
}

func asciiLower(s string) string {

	s, _, _ = strings.Cut(s, "\x00")
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 32
		}
	}
	return string(b)
}

// lookupText preserves the NUL handling of the original text lookups.
func lookupText(engine db.Engine, text string) string {
	if engine == db.EngineSQLite {
		return cstr(text)
	}
	return text
}

var sqliteLikeLiteral = strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`)

// nameComparer is the part of a database or transaction that name matching needs.
type nameComparer interface {
	Engine() db.Engine
	StringComparer() string
}

func accountNameLookup(d nameComparer, name string) (comparison, value string) {
	engine := d.Engine()
	name = lookupText(engine, name)
	if engine == db.EngineSQLite && strings.ContainsAny(name, `\%_`) {
		return d.StringComparer() + `? ESCAPE '\'`, sqliteLikeLiteral.Replace(name)
	}
	return d.StringComparer() + "?", name
}

func u(n uint32) string     { return strconv.FormatUint(uint64(n), 10) }
func i(n int32) string      { return strconv.FormatInt(int64(n), 10) }
func itoa64(n int64) string { return strconv.FormatInt(n, 10) }

func (s *store) cachedGUID(name string) (guidCacheEntry, bool) {
	if !s.canCacheNames() {
		return guidCacheEntry{}, false
	}
	s.mu.Lock()
	entry, ok := s.guids[asciiLower(name)]
	s.mu.Unlock()
	return entry, ok
}

func (s *store) isNameMissing(name string) bool {
	if !s.canCacheNames() {
		return false
	}
	now := s.now().UnixMilli()
	key := asciiLower(name)
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.missing[key]
	if !ok {
		return false
	}
	if entry.expired(now) {
		delete(s.missing, key)
		return false
	}
	// A MySQL collation may distinguish spellings with the same cache key.
	return s.db.Engine() == db.EngineSQLite || entry.spelling == name
}

func (s *store) cacheMissingName(name string) {
	if !s.canCacheNames() {
		return
	}
	now := s.now().UnixMilli()
	key := asciiLower(name)
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, cached := s.missing[key]; !cached && len(s.missing) >= nameMissMax {
		for key, entry := range s.missing {
			if entry.expired(now) {
				delete(s.missing, key)
			}
		}
		if len(s.missing) >= nameMissMax {
			clear(s.missing)
		}
	}
	s.missing[key] = nameMiss{expiresAt: now + nameMissTTL.Milliseconds(), spelling: name}
}

// PlayerExistsByName uses the same cache as GetGUIDByName.
func (s *store) PlayerExistsByName(name string, multiworld, checkCache bool) (string, bool) {
	s.nameChange.RLock()
	defer s.nameChange.RUnlock()
	cacheMiss := !multiworld && checkCache
	if cacheMiss {
		if entry, ok := s.cachedGUID(name); ok {
			return entry.name, true
		}
		if s.isNameMissing(name) {
			return "", false
		}
	}
	return s.queryPlayerExistsByName(name, multiworld, cacheMiss)
}

func (s *store) queryPlayerExistsByName(name string, multiworld, cacheMiss bool) (string, bool) {
	d := s.db
	comparison, value := accountNameLookup(d, name)
	q := "SELECT `id`, `name` FROM `players` WHERE `name` " + comparison + " AND `deleted` = 0"
	if !multiworld {
		q += " AND `world_id` = " + s.worldID()
	}
	q += " LIMIT 1"
	r, err := d.StoreQuery(q, value)
	if r == nil {
		if err == nil && cacheMiss {
			s.cacheMissingName(name)
		}
		return "", false
	}
	defer r.Close()
	canonical := r.String("name")
	if !multiworld {
		s.cacheLocalGUID(uint32(r.Int("id")), canonical)
	}
	return canonical, true
}

// inserter matches DBInsert's batch boundaries using legacy SQL text lengths.
// It binds row values as parameters. SQLite groups consecutive rows up to a
// bound-parameter budget and sends them in order.
type inserter struct {
	d      db.DB
	prefix string
	multi  bool
	ph     string
	rows   [][]any
	size   int
}

// Flush before adding the next row when the current batch exceeds 8192 bytes.
const insertBufferLimit = 8192

// sqliteParamBudget caps bound parameters per grouped SQLite statement.
const sqliteParamBudget = 900

func newInserter(d db.DB, prefix string) *inserter {
	return &inserter{d: d, prefix: prefix, multi: d.MultiInsert()}
}

func (b *inserter) add(row ...any) bool {
	return b.addRow(row...) == nil
}

// A failed flush leaves the row that triggered it out of the batch.
func (b *inserter) addRow(row ...any) error {
	if b.ph == "" {
		b.ph = "(" + strings.TrimSuffix(strings.Repeat("?, ", len(row)), ", ") + ")"
	}
	if !b.multi {
		// A row wider than the budget still goes alone.
		if len(b.rows) > 0 && (len(b.rows)+1)*len(row) > sqliteParamBudget {
			if err := b.flushRows(); err != nil {
				return err
			}
		}
		b.rows = append(b.rows, row)
		return nil
	}
	n := b.rowTextLen(row)
	switch {
	case b.size == 0:
		b.rows, b.size = [][]any{row}, n
	case b.size > insertBufferLimit:
		if err := b.flushRows(); err != nil {
			return err
		}
		b.rows, b.size = [][]any{row}, n
	default:
		b.rows = append(b.rows, row)
		b.size += 1 + n
	}
	return nil
}

// rowTextLen measures the legacy tuple, including quotes and separators.
// The length controls batching. The full values still go to the driver.
func (b *inserter) rowTextLen(row []any) int {
	n := 2 + 2*(len(row)-1) // Parentheses and ", " between values.
	for _, v := range row {
		switch x := v.(type) {
		case int:
			n += len(strconv.FormatInt(int64(x), 10))
		case int8:
			n += len(strconv.FormatInt(int64(x), 10))
		case int16:
			n += len(strconv.FormatInt(int64(x), 10))
		case int32:
			n += len(strconv.FormatInt(int64(x), 10))
		case int64:
			n += len(strconv.FormatInt(x, 10))
		case uint:
			n += len(strconv.FormatUint(uint64(x), 10))
		case uint8:
			n += len(strconv.FormatUint(uint64(x), 10))
		case uint16:
			n += len(strconv.FormatUint(uint64(x), 10))
		case uint32:
			n += len(strconv.FormatUint(uint64(x), 10))
		case uint64:
			n += len(strconv.FormatUint(x, 10))
		case string:
			if x == "" || x[0] == 0 {
				n += 2
			} else {
				n += literalLen(b.d.EscapeString(x))
			}
		case []byte:
			if len(x) == 0 || x[0] == 0 {
				n += 2
			} else {
				n += literalLen(b.d.EscapeBlob(x))
			}
		case float64:
			t, _ := cppDouble(x)
			n += len(t)
		default:
			n += len(fmt.Sprint(v))
		}
	}
	return n
}

// literalLen preserves the original C-string truncation at embedded NULs
// under NO_BACKSLASH_ESCAPES. The full value is still bound to the query.
func literalLen(lit string) int {
	if i := strings.IndexByte(lit, 0); i >= 0 {
		return i + 1
	}
	return len(lit)
}

func (b *inserter) flush() bool {
	return b.flushRows() == nil
}

func (b *inserter) flushRows() error {
	if len(b.rows) == 0 {
		return nil
	}
	var sb strings.Builder
	sb.WriteString(b.prefix)
	args := make([]any, 0, len(b.rows)*len(b.rows[0]))
	for k, row := range b.rows {
		if k > 0 {
			sb.WriteString(",")
		}
		sb.WriteString(b.ph)
		args = append(args, row...)
	}
	b.rows, b.size = nil, 0
	_, err := b.d.Exec(sb.String(), args...)
	return err
}

// cppDouble matches C++ ostream's six significant digits.
// Non-finite values fail the save, just as their SQL literals did.
func cppDouble(v float64) (text string, ok bool) {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return "", false
	}
	return strconv.FormatFloat(v, 'g', 6, 64), true
}

// blob keeps empty BLOB distinct from NULL.
func blob(b []byte) []byte {
	if b == nil {
		return []byte{}
	}
	return b
}

// sqlUint64 sends the unsigned decimal string for values outside the signed int64 range.
func sqlUint64(v uint64) any {
	if v > math.MaxInt64 {
		return strconv.FormatUint(v, 10)
	}
	return int64(v)
}
