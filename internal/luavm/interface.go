// SPDX-License-Identifier: GPL-3.0-or-later

package luavm

import (
	"errors"
	"os"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"weak"

	lua "github.com/yuin/gopher-lua"
	"github.com/yuin/gopher-lua/parse"
)

// Options configures the Lua interface and its dependencies.
type Options struct {
	Name string
	// Stack is required and shared by all script interfaces on the owner goroutine.
	Stack *EnvStack
	// LibDir loads in filename order during InitState. An empty path disables loading.
	LibDir string
	// Register runs after opening standard libraries and before loading LibDir.
	Register func(*Interface)
	// StopTimer cancels each pending scheduler event when the Lua state closes.
	StopTimer func(eventID uint64)
	// OnClose releases state-owned registrations before the Lua state closes.
	OnClose func(*Interface)
	// PrepareRuntimeBuffer runs before setup for buffers invoked from a reserved callback environment.
	PrepareRuntimeBuffer func(*Env)
}

// TimerEvent stores a scheduled Lua callback and its arguments.
type TimerEvent struct {
	ScriptID int32
	Function *lua.LFunction
	Params   []lua.LValue // Original argument order after the delay.
	EventID  uint64       // Scheduler event ID.
	Setup    func(*Env)
	Finish   func(closing bool)
}

// Interface owns a Lua state and its loaded script events.
type Interface struct {
	Name string
	// Errors controls logging from LuaInterface::error via errors(false).
	Errors bool

	L          *lua.LState
	generation uint64
	stack      *EnvStack
	opts       Options

	lastError    string
	loadingFile  string
	bufferValues []lua.LValue
	boundBuffers []weak.Pointer[BoundBuffer]
	runningEvent int32
	events       map[int32]*lua.LFunction
	callbacks    map[int32]struct{}
	cacheFiles   map[int32]string
	callHandler  *lua.LFunction // Spare handler for CallFunction that has never been exposed to Lua.

	// Lua timer IDs start at 1001, independently of scheduler IDs.
	Timers    map[uint32]*TimerEvent
	LastTimer uint32

	ownerCheck  func() bool
	diagnostics missingAPIDiagnostics
}

// New creates a Lua interface with the supplied options and shared environment stack.
func New(o Options) *Interface {
	if o.Stack == nil {
		panic("luavm: Options.Stack is required")
	}
	return &Interface{
		Name:      o.Name,
		Errors:    true,
		stack:     o.Stack,
		opts:      o,
		LastTimer: 1000,
		Timers:    map[uint32]*TimerEvent{},
	}
}

// Stack returns the shared environment stack.
func (in *Interface) Stack() *EnvStack { return in.stack }

// State returns the current Lua state.
func (in *Interface) State() *lua.LState { return in.L }

// StateGeneration identifies the active VM, or returns zero when closed.
func (in *Interface) StateGeneration() uint64 {
	if in.L == nil {
		return 0
	}
	return in.generation
}

// LastError returns the last error message recorded by the interface.
func (in *Interface) LastError() string { return in.lastError }

// Env returns the active environment from the shared stack.
func (in *Interface) Env() *Env { return in.stack.Env() }

// ReserveEnv reserves a script environment on the shared stack.
func (in *Interface) ReserveEnv() bool { return in.stack.Reserve() }

// ReleaseEnv releases the current script environment on the shared stack.
func (in *Interface) ReleaseEnv() { in.stack.Release() }

// Error logs a Lua API error using the active script environment.
func (in *Interface) Error(function, desc string) { in.stack.Error(function, desc) }

// ErrorEx logs a Lua API error with the supplied function name and description.
func (in *Interface) ErrorEx(fn, desc string) { in.stack.Error(fn, desc) }

// InitState creates the Lua state and initializes its libraries and bindings.
func (in *Interface) InitState() bool {
	in.assertOwner("InitState")
	in.L = lua.NewState(lua.Options{
		// Lua 5.1 allows up to 20000 call frames.
		CallStackSize:       20000,
		RegistrySize:        5120,
		RegistryMaxSize:     1 << 20,
		RegistryGrowStep:    256,
		MinimizeStackMemory: true,
	})
	in.generation++
	in.events = map[int32]*lua.LFunction{}
	in.callbacks = map[int32]struct{}{}
	in.cacheFiles = map[int32]string{}
	fixStdlib(in.L)

	if in.opts.Register != nil {
		in.opts.Register(in)
	}
	if in.opts.LibDir != "" && !in.LoadDirectory(in.opts.LibDir) {
		in.stack.Logf("[Warning - LuaInterface::initState] Cannot load " + in.opts.LibDir + "\n")
	}

	in.runningEvent = EventIDUser
	return true
}

// CloseState closes the current Lua state and reports whether it was open.
func (in *Interface) CloseState() bool {
	in.assertOwner("CloseState")
	if in.L == nil {
		return false
	}
	for id := range in.Timers {
		in.cancelTimer(id, true)
	}
	if in.opts.OnClose != nil {
		in.opts.OnClose(in)
	}
	in.cacheFiles = map[int32]string{}
	in.Timers = map[uint32]*TimerEvent{}
	in.events = nil
	in.callbacks = nil
	in.callHandler = nil
	in.clearBoundBuffers()
	in.diagnostics.flush(in)
	in.L.Close()
	in.L = nil
	return true
}

// ReInitState closes the current state and initializes a fresh Lua state.
func (in *Interface) ReInitState() bool {
	in.CloseState()
	return in.InitState()
}

// Close cancels pending scheduler events before releasing the Lua state.
func (in *Interface) Close() {
	in.assertOwner("Close")
	in.CloseState()
}

// LoadBuffer compiles and runs the supplied Lua source.
func (in *Interface) LoadBuffer(text string) bool { return in.LoadBufferWith(text, nil) }

// LoadBufferWith compiles and runs the supplied Lua source with optional environment setup.
func (in *Interface) LoadBufferWith(text string, setup func(*Env)) bool {
	in.assertOwner("LoadBuffer")
	fn, err := in.compile([]byte(text), bufferChunkName)
	if err != nil {
		return in.bufferSyntaxError(err.Error())
	}
	return in.runBufferChunk(fn, text, setup)
}

func (in *Interface) bufferSyntaxError(message string) bool {
	in.lastError = message
	in.Error("", message)
	return false
}

func (in *Interface) runBufferChunk(fn *lua.LFunction, text string, setup func(*Env)) bool {
	in.loadingFile = text
	// Runtime buffer callers reserve an outer environment without setting a script ID.
	if caller := in.stack.current(); caller != nil && caller.ScriptID == 0 && in.opts.PrepareRuntimeBuffer != nil {
		prepare := setup
		setup = func(env *Env) {
			in.opts.PrepareRuntimeBuffer(env)
			if prepare != nil {
				prepare(env)
			}
		}
	}
	return in.runChunk(fn, "LuaInterface::loadBuffer", setup)
}

// LoadFile reads, compiles, and runs a Lua source file.
func (in *Interface) LoadFile(file string) bool { return in.LoadFileWith(file, nil) }

// LoadFileWith reads, compiles, and runs a Lua source file with optional environment setup.
func (in *Interface) LoadFileWith(file string, setup func(*Env)) bool {
	in.assertOwner("LoadFile")
	data, err := ReadChunk(file)
	if err != nil {
		return in.fileLoadError(err)
	}
	return in.LoadChunkWith(file, data, setup)
}

// LoadChunkWith compiles and runs file contents already in memory with optional environment setup.
func (in *Interface) LoadChunkWith(file string, data []byte, setup func(*Env)) bool {
	in.assertOwner("LoadChunkWith")
	fn, err := in.compile(data, chunkID(file))
	if err != nil {
		return in.fileLoadError(err)
	}
	in.loadingFile = file
	return in.runChunk(fn, "LuaInterface::loadFile", setup)
}

func (in *Interface) fileLoadError(err error) bool {
	in.diagnostics.emit(in, diagnosticKey{})
	in.lastError = err.Error()
	in.stack.Logf("[Error - LuaInterface::loadFile] " + in.lastError + "\n")
	return false
}

// LoadDirectory loads .lua files in name order and stops at the first failure.
func (in *Interface) LoadDirectory(dir string) bool { return in.LoadDirectoryWith(dir, nil) }

// LoadDirectoryWith runs the Lua files in a directory with optional environment setup.
func (in *Interface) LoadDirectoryWith(dir string, setup func(*Env)) bool {
	return in.loadDirectory(dir, setup)
}

func directoryPrefix(dir string) string {
	if !strings.HasSuffix(dir, "/") {
		return dir + "/"
	}
	return dir
}

func (in *Interface) loadDirectory(dir string, setup func(*Env)) bool {
	in.assertOwner("LoadDirectory")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	entryPrefix := directoryPrefix(dir)
	var files []string
	for _, e := range entries {
		s := e.Name()
		isDir := e.IsDir()
		if e.Type()&os.ModeSymlink != 0 { // Match Boost directory_iterator::status by following symlinks.
			if st, err := os.Stat(entryPrefix + s); err == nil {
				isDir = st.IsDir()
			}
		}
		if !isDir && len(s) > 4 && s[len(s)-4:] == ".lua" {
			files = append(files, s)
		}
	}
	sort.Strings(files)
	for _, f := range files {
		if !in.LoadFileWith(entryPrefix+f, setup) {
			return false
		}
	}
	return true
}

func (in *Interface) compile(src []byte, display string) (*lua.LFunction, error) {
	return compileChunk(in.L, string(src), display, display)
}

// LoadCString compiles up to the first NUL and uses the source as the chunk name.
func LoadCString(L *lua.LState, source string) (*lua.LFunction, error) {
	source, _, _ = strings.Cut(source, "\x00")
	return compileChunk(L, source, source, chunkSource(source))
}

func compileChunk(L *lua.LState, source, name, display string) (*lua.LFunction, error) {
	fn, err := Load(L, strings.NewReader(source), name)
	if err == nil {
		setShortSource(fn.Proto, &display)
		return fn, nil
	}
	message, _, _ := chunkSyntax(err, display)
	return nil, errors.New(message)
}

func chunkSyntax(err error, display string) (message string, line int, lineText string) {
	var perr *parse.Error
	var api *lua.ApiError
	if errors.As(err, &api) && errors.As(api.Cause, &perr) {
		if perr.Pos.Line == parse.EOF {
			return display + ": " + perr.Message + " near <eof>", 0, ""
		}
		lineText = display + ":" + strconv.Itoa(perr.Pos.Line) + ":"
		return lineText + " " + perr.Message + " near '" + perr.Token + "'", perr.Pos.Line, lineText
	}
	var compiler *lua.CompileError
	if errors.As(err, &api) && errors.As(api.Cause, &compiler) && compiler.Line > 0 {
		lineText = "compile error near line(" + strconv.Itoa(compiler.Line) + ")"
		return errText(err), compiler.Line, lineText
	}
	return errText(err), 0, ""
}

func (in *Interface) runChunk(fn *lua.LFunction, who string, setup func(*Env)) bool {
	if !in.stack.Reserve() {
		// r3777 indexes past the environment stack at this point.
		in.stack.Logf("[Error - " + who + "] Call stack overflow.\n")
		return false
	}
	env := in.stack.Env()
	env.SetScriptID(EventIDLoading, in)
	if in.stack.LoadHook != nil {
		in.stack.LoadHook(env)
	}
	if setup != nil {
		setup(env)
	}

	in.L.Push(fn)
	if err := in.L.PCall(0, 0, nil); err != nil {
		in.reportCallError(err)
		in.stack.Release()
		return false
	}
	in.stack.Release()
	return true
}

// GetEvent moves a global function into the event table. IDs start at 1000.
func (in *Interface) GetEvent(eventName string) int32 {
	in.assertOwner("GetEvent")
	fn, ok := in.L.GetGlobal(eventName).(*lua.LFunction)
	if !ok {
		return -1
	}
	in.events[in.runningEvent] = fn
	in.L.SetGlobal(eventName, lua.LNil)

	in.cacheFiles[in.runningEvent] = in.loadingFile + ":" + eventName
	in.runningEvent++
	return in.runningEvent - 1
}

// GetCallback registers a function whose lifetime is owned by a combat object.
func (in *Interface) GetCallback(name string) int32 {
	id := in.GetEvent(name)
	if id != -1 {
		in.callbacks[id] = struct{}{}
	}
	return id
}

// EventFunction returns the function registered for an event ID, or nil if it is absent.
func (in *Interface) EventFunction(id int32) *lua.LFunction { return in.events[id] }

// DiscardEvent releases the event without recycling its ID.
func (in *Interface) DiscardEvent(id int32) {
	in.assertOwner("DiscardEvent")
	delete(in.events, id)
	delete(in.callbacks, id)
	delete(in.cacheFiles, id)
}

// GetScript returns the source label associated with a script ID.
func (in *Interface) GetScript(scriptID int32) string {
	if scriptID != EventIDLoading {
		if s, ok := in.cacheFiles[scriptID]; ok {
			return s
		}
		return "(Unknown script file)"
	}
	return in.loadingFile
}

// PushFunction pushes the registered event function and reports whether it was found.
func (in *Interface) PushFunction(id int32) bool {
	in.assertOwner("PushFunction")
	if fn, ok := in.events[id]; ok {
		in.L.Push(fn)
		return true
	}
	return false
}

// CallFunction uses Lua truthiness and reports protected-call failures through Error.
func (in *Interface) CallFunction(params int) bool {
	in.assertOwner("CallFunction")
	L := in.L
	size := L.GetTop()
	handler := in.callHandler
	in.callHandler = nil // A nested call must take a separate handler.
	if handler == nil || handler.Env != L.Env {
		handler = L.NewFunction(handleFunction)
	}
	result := false
	if err := L.PCall(params, 1, handler); err != nil {
		in.reportCallError(err)
	} else {
		// A failing call can expose its handler through debug.getinfo in traceback.
		if in.L == L {
			in.callHandler = handler
		}
		result = lua.LVAsBool(L.Get(-1))
		L.Pop(1)
	}
	if L.GetTop()+params+1 != size {
		in.Error("", "Stack size changed!")
	}
	return result
}

// CallRaw invokes a protected call without a traceback handler, as combat callbacks expect.
func (in *Interface) CallRaw(params, results int) (values []lua.LValue, ok bool) {
	in.assertOwner("CallRaw")
	L := in.L
	size := L.GetTop()
	ok = true
	if err := L.PCall(params, results, nil); err != nil {
		in.reportCallError(err)
		ok = false
	} else {
		for i := results; i >= 1; i-- {
			values = append(values, L.Get(-i))
		}
		L.Pop(results)
	}
	if L.GetTop()+params+1 != size {
		in.Error("", "Stack size changed!")
	}
	return values, ok
}

func handleFunction(L *lua.LState) int {
	dbg, ok := L.GetGlobal("debug").(*lua.LTable)
	if !ok {
		return 1
	}
	tb, ok := L.GetField(dbg, "traceback").(*lua.LFunction)
	if !ok {
		return 1
	}
	L.Push(tb)
	L.Push(L.Get(1))
	L.Push(lua.LNumber(2))
	L.Call(2, 1)
	return 1
}

// ExecuteTimer runs the callback registered for the timer index.
func (in *Interface) ExecuteTimer(eventIndex uint32) {
	in.ExecuteTimerObserved(eventIndex, nil)
}

// CancelTimer cancels the indexed timer and reports whether it was pending.
func (in *Interface) CancelTimer(eventIndex uint32) bool {
	in.assertOwner("CancelTimer")
	return in.cancelTimer(eventIndex, false)
}

func (in *Interface) cancelTimer(eventIndex uint32, closing bool) bool {
	t, ok := in.Timers[eventIndex]
	if !ok {
		return false
	}
	if in.opts.StopTimer != nil {
		in.opts.StopTimer(t.EventID)
	}
	delete(in.Timers, eventIndex)
	if t.Finish != nil {
		t.Finish(closing)
	}
	return true
}

// ExecuteTimerObserved invokes enter after reserving the timer's script environment.
func (in *Interface) ExecuteTimerObserved(eventIndex uint32, enter func()) (result, executed bool) {
	in.assertOwner("ExecuteTimer")
	t, ok := in.Timers[eventIndex]
	if !ok {
		return false, false
	}
	delete(in.Timers, eventIndex)
	if !in.stack.Reserve() {
		if t.Finish != nil {
			t.Finish(false)
		}
		in.stack.Logf("[Error - LuaInterface::executeTimer] Call stack overflow.\n")
		return false, false
	}
	// Timer retirement must be visible to the outermost environment's idle hook.
	defer in.stack.Release()
	if t.Finish != nil {
		defer t.Finish(false)
	}
	L := in.L
	L.Push(t.Function)
	for _, p := range t.Params {
		L.Push(p)
	}
	env := in.stack.Env()
	env.SetTimerEvent()
	env.SetScriptID(t.ScriptID, in)
	if t.Setup != nil {
		t.Setup(env)
	}
	if enter != nil {
		enter()
	}
	return in.CallFunction(len(t.Params)), true
}

// GlobalString reads a global as a string, falling back to the supplied default.
func (in *Interface) GlobalString(id, def string) string {
	switch v := in.L.GetGlobal(id).(type) {
	case lua.LString:
		return string(v)
	case lua.LNumber:
		return FormatNumber(float64(v))
	}
	return def
}

// GlobalBool reads a global as a boolean, falling back to the supplied default.
func (in *Interface) GlobalBool(id string, def bool) bool {
	if b, ok := in.L.GetGlobal(id).(lua.LBool); ok {
		return bool(b)
	}
	d := "no"
	if def {
		d = "yes"
	}
	return booleanString(in.GlobalString(id, d))
}

// GlobalDouble reads a global as a floating-point number, falling back to the supplied default.
func (in *Interface) GlobalDouble(id string, def float64) float64 {
	switch v := in.L.GetGlobal(id).(type) {
	case lua.LNumber:
		return float64(v)
	case lua.LString:
		if n, ok := stringToNumber(string(v)); ok {
			return n
		}
	}
	return def
}

// GlobalNumber reads a global as a number and converts it to a signed 32-bit integer.
func (in *Interface) GlobalNumber(id string, def int32) int32 {
	return int32(in.GlobalDouble(id, float64(def)))
}

// ReadChunk preserves the shebang newline so diagnostics match the source line numbers.
func ReadChunk(path string) ([]byte, error) {
	return readChunk(path, path, os.ReadFile)
}

func readChunk(path, display string, readFile func(string) ([]byte, error)) ([]byte, error) {
	data, err := readFile(path)
	if err != nil {
		var en syscall.Errno
		msg := err.Error()
		if errors.As(err, &en) {
			msg = en.Error()
			if msg != "" {
				msg = strings.ToUpper(msg[:1]) + msg[1:]
			}
		}
		return nil, errors.New("cannot open " + display + ": " + msg)
	}
	if len(data) >= 3 && data[0] == 0xEF && data[1] == 0xBB && data[2] == 0xBF {
		data = data[3:]
	}
	if len(data) > 0 && data[0] == '#' {
		i := 0
		for i < len(data) && data[i] != '\n' {
			i++
		}
		data = data[i:]
	}
	return data, nil
}

// Lua 5.1 truncates file chunk names to "..." and their final 52 bytes.
func chunkID(path string) string {
	const max = 60 - len(" '...' ") - 1
	if len(path) <= max {
		return path
	}
	return "..." + path[len(path)-max:]
}

// ErrText formats an error for the Lua interface.
func ErrText(err error) string { return errText(err) }

// Convert only string and number errors, without the gopher-lua traceback.
func errText(err error) string {
	var api *lua.ApiError
	if errors.As(err, &api) {
		return chunkErrorText(ToString(api.Object))
	}
	return err.Error()
}

func booleanString(s string) bool {
	s = strings.ToLower(s)
	if s == "yes" || s == "true" {
		return true
	}
	n, i := 0, 0
	for i < len(s) && (s[i] == ' ' || (s[i] >= '\t' && s[i] <= '\r')) {
		i++
	}
	neg := false
	if i < len(s) && (s[i] == '+' || s[i] == '-') {
		neg = s[i] == '-'
		i++
	}
	for ; i < len(s) && s[i] >= '0' && s[i] <= '9'; i++ {
		n = n*10 + int(s[i]-'0')
		if n > 1<<31 {
			break
		}
	}
	return !neg && n > 0
}

// Whitespace accepted by isspace in the C locale.
const cSpace = " \t\n\v\f\r"

// Use Lua 5.1 strtod rules, including hexadecimal numbers and C-locale whitespace.
func stringToNumber(s string) (float64, bool) {
	s = strings.Trim(s, cSpace)
	if s == "" || strings.ContainsRune(s, '_') {
		return 0, false
	}
	body := strings.TrimLeft(s, "+-")
	if len(s)-len(body) > 1 {
		return 0, false
	}
	if len(body) > 2 && body[0] == '0' && (body[1] == 'x' || body[1] == 'X') {
		if !strings.ContainsAny(body, "pP") {
			s += "p0" // Go requires a binary exponent on hexadecimal floats.
		}
	}
	n, err := strconv.ParseFloat(s, 64)
	if err != nil {
		var ne *strconv.NumError
		if errors.As(err, &ne) && ne.Err == strconv.ErrRange {
			return n, true
		}
		return 0, false
	}
	return n, true
}
