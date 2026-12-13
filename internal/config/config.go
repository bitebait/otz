// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	lua "github.com/yuin/gopher-lua"

	"github.com/bitebait/otz/internal/luavm"
	"github.com/bitebait/otz/internal/tools"
)

// DefaultFile is the path used when neither the caller nor the command line selects a configuration file.
const DefaultFile = "config.lua"

const (
	EncryptionPlain  int32 = 0
	EncryptionMD5    int32 = 1
	EncryptionSHA1   int32 = 2
	EncryptionSHA256 int32 = 3
	EncryptionSHA512 int32 = 4
)

// Bound config execution so a Lua loop cannot stall startup.

const loadTimeout = 60 * time.Second

type kind uint8

const (
	kString kind = iota
	kNumber
	kDouble
	kBool
)

type spec struct {
	kind      kind
	key       int
	name      string
	once      bool
	defStr    string
	defNum    float64
	defBool   bool
	refNumber NumberKey
	hasRef    bool
}

// Overrides take precedence on initial load. Empty strings and zero mean unset.
type Overrides struct {
	ConfigFile    string // --config
	DataDirectory string // --data-directory
	IP            string // --ip
	LoginPort     int32  // --login-port
	GamePort      int32  // --game-port
	AdminPort     int32  // --admin-port
	ManagerPort   int32  // --manager-port
	StatusPort    int32  // --status-port
	RunFile       string // --runfile
	OutputLog     string // --log
	Closed        bool   // --closed
	NoScript      bool   // --no-script
}

// Config is immutable after loading.
type Config struct {
	str            [stringConfigCount]string
	num            [numberConfigCount]int32
	dbl            [lastDoubleConfig]float64
	boo            [boolConfigCount]bool
	globals        map[string]Value
	shield         NetworkShield
	shieldOptIn    NetworkShieldOptIn
	ov             Overrides
	obs            Observability
	autoLoot       AutoLootOptions
	chatCast       ChatCast
	gameplayOptIn  GameplayOptIn
	worldShield    WorldShield
	clientEncoding ClientEncoding
	loaded         bool
}

// Value represents a Lua configuration value converted to its Go equivalent.
type Value any

// Table preserves Lua table entries with keys of any supported type.
type Table struct {
	Pairs []Pair
}

// Pair holds one converted key and value from a Lua table.
type Pair struct{ Key, Val Value }

// LoadError preserves the original boot message and makes the Lua diagnostic available separately.
type LoadError struct {
	Path string
	Err  error
}

// Error returns the startup message for the configuration file that failed to load.
func (e *LoadError) Error() string { return "Unable to load " + e.Path + "!" }

// Unwrap exposes the underlying diagnostic for error inspection.
func (e *LoadError) Unwrap() error { return e.Err }

// Detail returns the underlying loader diagnostic, or the empty string when none is available.
func (e *LoadError) Detail() string {
	if e.Err == nil {
		return ""
	}
	return e.Err.Error()
}

// Load evaluates the Lua file without command-line overrides.
func Load(path string) (*Config, error) { return LoadWith(path, Overrides{}) }

// LoadWith applies explicit startup overrides while evaluating the Lua configuration.
func LoadWith(path string, ov Overrides) (*Config, error) {
	if ov.ConfigFile != "" {
		path = ov.ConfigFile
	}
	if path == "" {
		path = DefaultFile
	}
	c := newConfig(path, ov)
	if err := c.run(path, false); err != nil {
		return nil, err
	}
	c.afterFirstLoad()
	c.loaded = true
	return c, nil
}

func newConfig(path string, ov Overrides) *Config {
	c := &Config{ov: ov}

	c.num[Encryption] = EncryptionSHA1
	c.str[ConfigFile] = path
	c.num[LoginPort], c.num[GamePort], c.num[AdminPort] = ov.LoginPort, ov.GamePort, ov.AdminPort
	c.num[ManagerPort], c.num[StatusPort] = ov.ManagerPort, ov.StatusPort
	c.str[DataDirectory], c.str[Ip] = ov.DataDirectory, ov.IP
	c.str[Runfile], c.str[OutputLog] = ov.RunFile, ov.OutputLog
	c.boo[LoginOnlyLoginserver], c.boo[StartClosed] = false, ov.Closed
	c.boo[ScriptSystem] = !ov.NoScript
	return c
}

// ErrNotLoaded indicates that a snapshot has no initial configuration to reload.
var ErrNotLoaded = errors.New("config: not loaded")

// Reload keeps startup-only keys and returns a new snapshot on success.
func (c *Config) Reload() (*Config, error) {
	if !c.loaded {
		return nil, ErrNotLoaded
	}
	n := *c
	n.globals = nil
	if err := n.run(c.str[ConfigFile], true); err != nil {
		return nil, err
	}
	return &n, nil
}

func (c *Config) afterFirstLoad() {
	c.str[DataDirectory] = strings.TrimRight(c.str[DataDirectory], "/") + "/"
	c.str[LogsDirectory] = strings.TrimRight(c.str[LogsDirectory], "/") + "/"
	switch tools.AsLowerCaseString(c.str[EncryptionType]) {
	case "md5":
		c.num[Encryption] = EncryptionMD5
	case "sha1":
		c.num[Encryption] = EncryptionSHA1
	case "sha256":
		c.num[Encryption] = EncryptionSHA256
	case "sha512":
		c.num[Encryption] = EncryptionSHA512
	default:
		c.num[Encryption] = EncryptionPlain
	}
}

func (c *Config) run(path string, reload bool) error {
	L := lua.NewState()
	defer L.Close()
	luavm.FixLoaders(L)
	ctx, cancel := context.WithTimeout(context.Background(), loadTimeout)
	defer cancel()
	L.SetContext(ctx)

	before := map[string]struct{}{}
	L.G.Global.ForEach(func(k, _ lua.LValue) {
		if s, ok := k.(lua.LString); ok {
			before[string(s)] = struct{}{}
		}
	})
	if err := luavm.DoFile(L, path); err != nil {
		return &LoadError{Path: path, Err: err}
	}

	g := &globalReader{L: L}
	if !reload {
		autoLoot, err := readAutoLoot(g)
		if err != nil {
			return &LoadError{Path: path, Err: err}
		}
		c.autoLoot = autoLoot
	}
	if !reload {
		shield, err := readNetworkShield(g)
		if err != nil {
			return &LoadError{Path: path, Err: err}
		}
		c.shield = shield
		obs, err := readObservability(g)
		if err != nil {
			return err
		}
		c.obs = obs
		chatCast, err := readChatCast(g)
		if err != nil {
			return &LoadError{Path: path, Err: err}
		}
		c.chatCast = chatCast
	}
	worldShield, err := readWorldShield(g)
	if err != nil {
		return &LoadError{Path: path, Err: err}
	}
	c.worldShield = worldShield
	gameplayOptIn, err := readGameplayOptIn(g)
	if err != nil {
		return &LoadError{Path: path, Err: err}
	}
	c.gameplayOptIn = gameplayOptIn
	clientEncoding, err := readClientEncoding(g)
	if err != nil {
		return &LoadError{Path: path, Err: err}
	}
	c.clientEncoding = clientEncoding
	c.readSpecs(g, specs, reload)
	c.readSpecs(g, multiRevSpecs, reload)
	c.shieldOptIn = readNetworkShieldOptIn(g)
	c.resolveHouseStorage(g)

	snap := map[string]Value{}
	conv := &converter{seen: map[*lua.LTable]struct{}{}}
	L.G.Global.ForEach(func(k, v lua.LValue) {
		ks, ok := k.(lua.LString)
		if !ok {
			return
		}
		if _, old := before[string(ks)]; old {
			if _, isFn := v.(*lua.LFunction); isFn {
				return
			}
			if _, isTbl := v.(*lua.LTable); isTbl {
				return
			}
		}
		if val, ok := conv.convert(v); ok {
			snap[string(ks)] = val
		}
	})
	c.globals = snap
	return nil
}

func (c *Config) readSpecs(g *globalReader, list []spec, reload bool) {
	vm := luavm.Interface{L: g.L}
	for i := range list {
		sp := &list[i]
		if sp.once && (reload || !c.isUnset(sp)) {
			continue
		}
		name := g.configName(sp.name)
		switch sp.kind {
		case kString:
			c.str[sp.key] = g.str(name, sp.defStr)
		case kNumber:
			def := sp.defNum
			if sp.hasRef {
				def = float64(c.num[sp.refNumber])
			}
			c.num[sp.key] = toInt32(vm.GlobalDouble(name, def))
		case kDouble:
			c.dbl[sp.key] = vm.GlobalDouble(name, sp.defNum)
		case kBool:
			c.boo[sp.key] = g.boolean(name, sp.defBool)
		}
	}
}

func (c *Config) isUnset(sp *spec) bool {
	switch sp.kind {
	case kString:
		return c.str[sp.key] == "" || !isOverridableString(sp.key)
	case kNumber:
		return c.num[sp.key] == 0 || !isOverridableNumber(sp.key)
	}
	return true
}

func isOverridableString(k int) bool {
	switch StringKey(k) {
	case DataDirectory, LogsDirectory, Ip, Runfile, OutputLog:
		return true
	}
	return false
}

func isOverridableNumber(k int) bool {
	switch NumberKey(k) {
	case LoginPort, GamePort, AdminPort, ManagerPort, StatusPort:
		return true
	}
	return false
}

// Match x86-64 conversion: truncate toward zero and use INT32_MIN for out-of-range results.
func toInt32(f float64) int32 {
	if math.IsNaN(f) || f >= 2147483648.0 || f <= -2147483649.0 {
		return math.MinInt32
	}
	return int32(f)
}

type globalReader struct{ L *lua.LState }

func luaIsString(v lua.LValue) bool {
	switch v.(type) {
	case lua.LString, lua.LNumber:
		return true
	}
	return false
}

// Lua 5.1 formats numbers with %.14g.
func luaToString(v lua.LValue) string {
	switch t := v.(type) {
	case lua.LString:
		return string(t)
	case lua.LNumber:
		return formatNumber(float64(t))
	}
	return ""
}

func formatNumber(f float64) string {
	switch {
	case math.IsInf(f, 1):
		return "inf"
	case math.IsInf(f, -1):
		return "-inf"
	case math.IsNaN(f):
		return "nan"
	}
	return fmt.Sprintf("%.14g", f)
}

func (g *globalReader) get(name string) lua.LValue { return g.L.GetGlobal(name) }

func (g *globalReader) str(name, def string) string {
	v := g.get(name)
	if !luaIsString(v) {
		return def
	}
	return luaToString(v)
}

func (g *globalReader) boolean(name string, def bool) bool {
	v := g.get(name)
	if b, ok := v.(lua.LBool); ok {
		return bool(b)
	}
	d := "no"
	if def {
		d = "yes"
	}
	return tools.BooleanString(g.str(name, d))
}

// Cut cycles on the second visit. Lua functions and userdata become nil.

type converter struct{ seen map[*lua.LTable]struct{} }

func (c *converter) convert(v lua.LValue) (Value, bool) {
	switch t := v.(type) {
	case *lua.LNilType:
		return nil, true
	case lua.LBool:
		return bool(t), true
	case lua.LNumber:
		return float64(t), true
	case lua.LString:
		return string(t), true
	case *lua.LTable:
		if _, cyc := c.seen[t]; cyc {
			return nil, true
		}
		c.seen[t] = struct{}{}
		defer delete(c.seen, t)
		out := &Table{}
		t.ForEach(func(k, val lua.LValue) {
			kk, ok1 := c.convert(k)
			vv, ok2 := c.convert(val)
			if ok1 && ok2 {
				out.Pairs = append(out.Pairs, Pair{Key: kk, Val: vv})
			}
		})
		return out, true
	}
	return nil, false
}

// String returns the text for k, or an empty string for an invalid key.
func (c *Config) String(k StringKey) string {
	if k >= 0 && k < stringConfigCount {
		return c.str[k]
	}
	return ""
}

// Number returns the signed integer for k, or zero for an invalid key.
func (c *Config) Number(k NumberKey) int32 {
	if k >= 0 && k < numberConfigCount {
		return c.num[k]
	}
	return 0
}

// Double returns the floating-point value for k, or zero for an invalid key.
func (c *Config) Double(k DoubleKey) float64 {
	if k >= 0 && k < lastDoubleConfig {
		return c.dbl[k]
	}
	return 0
}

// Bool returns the flag for k, or false for an invalid key.
func (c *Config) Bool(k BoolKey) bool {
	if k >= 0 && k < boolConfigCount {
		return c.boo[k]
	}
	return false
}

// Raw returns the converted value of the Lua global named key.
func (c *Config) Raw(key string) Value { return c.globals[key] }

// Overrides returns the startup arguments associated with the snapshot.
func (c *Config) Overrides() Overrides { return c.ov }

// ErrKey indicates an indexed configuration key is outside its valid range.
var ErrKey = errors.New("config: key out of range")

// WithString returns a copy with one text setting replaced.
func (c *Config) WithString(k StringKey, v string) (*Config, error) {
	if k < 0 || k >= stringConfigCount {
		return c, fmt.Errorf("[Warning - ConfigManager::setString] %d: %w", int(k), ErrKey)
	}
	n := *c
	n.str[k] = v
	return &n, nil
}

// WithNumber returns a copy with one integer setting replaced.
func (c *Config) WithNumber(k NumberKey, v int32) (*Config, error) {
	if k < 0 || k >= numberConfigCount {
		return c, fmt.Errorf("[Warning - ConfigManager::setNumber] %d: %w", int(k), ErrKey)
	}
	n := *c
	n.num[k] = v
	return &n, nil
}

// WithBool returns a copy with one flag replaced.
func (c *Config) WithBool(k BoolKey, v bool) (*Config, error) {
	if k < 0 || k >= boolConfigCount {
		return c, fmt.Errorf("[Warning - ConfigManager::setBool] %d: %w", int(k), ErrKey)
	}
	n := *c
	n.boo[k] = v
	return &n, nil
}
