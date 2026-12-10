package tablecompare

import (
	"strings"
	"testing"

	baseline "example.invalid/gopher-lua-baseline"
	candidate "example.invalid/gopher-lua-candidate"
	upstream "github.com/yuin/gopher-lua"
)

// Each operation records raw values, metamethod calls and cursor successors.
// The ordered trace also records every key and value in a fresh traversal.
const probe = `
function replay(input, sparse, baseline)
    local obj, fn, thread = {}, function() end, coroutine.create(function() end)
    local keys = {"", "1", "a\000b", false, true, -1, -17, obj, fn, thread}
    local values = {false, true, -1/(1/0), 1/(1/0), 1.5, 1/0, 0/0, "", "a\000b", obj, fn, thread}
    if sparse then
        for _, k in ipairs({2, 1, 9, 3}) do keys[#keys + 1] = k end
        for i = 1, 80 do keys[#keys + 1] = "churn" .. i end
    end
    local ids = {}
    for i, k in ipairs(keys) do ids[k] = i end
    local function repr(v)
        if v == nil then return "nil" end
        if v == obj then return "obj" end
        if v == fn then return "fn" end
        if v == thread then return "thread" end
        local kind = type(v)
        if kind == "number" then
            if v ~= v then return "nan" end
            if v == 1/0 then return "inf" end
            if v == 0 then return 1/v < 0 and "-0" or "0" end
        end
        return kind .. ":" .. tostring(v)
    end
    local t, meta, ordered, common, cursors = {}, {}, {}, {}, {}
    local function write(key, value)
        -- A missing integer write is a no-op even if the baseline has array capacity.
        if baseline and value == nil and type(key) == "number"
            and key > 0 and key % 1 == 0 and rawget(t, key) == nil then return end
        rawset(t, key, value)
    end
    local relay
    relay = setmetatable({}, {
        __index = function(self, key)
            assert(self == relay)
            meta[#meta + 1] = "get:" .. ids[key]
            return false
        end,
        __newindex = function(self, key, value)
            assert(self == relay)
            meta[#meta + 1] = "set:" .. ids[key] .. ":" .. repr(value)
            write(key, value)
        end
    })
    setmetatable(t, {__index = relay, __newindex = relay})
    for i = 1, #input - 1, 2 do
        local a, b = string.byte(input, i, i + 1)
        local key = keys[a % #keys + 1]
        local op, value = b % 8, values[math.floor(b/8) % #values + 1]
        local read = ""
        if op == 0 then
            write(key, nil)
        elseif op == 1 then
            t[key] = nil
        elseif op == 2 then
            cursors[b % 3 + 1] = key
        elseif op == 3 then
            read = repr(t[key])
        elseif op == 4 then
            t[key] = value
        else
            write(key, value)
        end
        local seen, k = {}, nil
        local order = {}
        while true do
            local v
            k, v = next(t, k)
            if k == nil then break end
            assert(ids[k] and not seen[k], "unexpected or repeated iteration key")
            seen[k] = repr(v)
            order[#order + 1] = ids[k] .. "=" .. seen[k]
        end
        for j = 1, 3 do
            if cursors[j] ~= nil then
                local k, v = next(t, cursors[j])
                order[#order + 1] = (ids[k] or "missing") .. "=" .. repr(v)
            end
        end
        ordered[#ordered + 1] = table.concat(order, ",")
        local raw = {}
        for j, k in ipairs(keys) do
            local v = rawget(t, k)
            if v ~= nil then
                assert(seen[k] == repr(v), "iteration omitted or changed a live entry")
                raw[#raw + 1] = j .. "=" .. repr(v)
            end
        end
        common[#common + 1] = table.concat(raw, ",") .. ";" .. read .. ";" .. table.concat(meta, ",")
        meta = {}
    end
    return table.concat(ordered, "\n"), table.concat(common, "\n")
end
`

type runner func(string, bool) (ordered, common string, err error)

func newRunner[V interface{ String() string }, F any](
	t *testing.F, load func(string) error, global func(string) V, push func(V),
	call func(int, int, *F) error, get func(int) V, pop func(int),
	literal func(string) V, flag func(bool) V, closeState func(), baselineFork bool,
) runner {
	t.Helper()
	t.Cleanup(closeState)
	if err := load(probe); err != nil {
		t.Fatal(err)
	}
	fn := global("replay")
	return func(input string, sparse bool) (string, string, error) {
		push(fn)
		push(literal(input))
		push(flag(sparse))
		push(flag(baselineFork))
		if err := call(3, 2, nil); err != nil {
			return "", "", err
		}
		ordered, common := get(-2).String(), get(-1).String()
		pop(2)
		return ordered, common, nil
	}
}

func FuzzTableTraversal(f *testing.F) {
	a, b, u := candidate.NewState(), baseline.NewState(), upstream.NewState()
	runCandidate := newRunner(f, a.DoString, a.GetGlobal, a.Push, a.PCall, a.Get, a.Pop,
		func(s string) candidate.LValue { return candidate.LString(s) }, func(b bool) candidate.LValue { return candidate.LBool(b) }, a.Close, false)
	runBaseline := newRunner(f, b.DoString, b.GetGlobal, b.Push, b.PCall, b.Get, b.Pop,
		func(s string) baseline.LValue { return baseline.LString(s) }, func(b bool) baseline.LValue { return baseline.LBool(b) }, b.Close, true)
	runUpstream := newRunner(f, u.DoString, u.GetGlobal, u.Push, u.PCall, u.Get, u.Pop,
		func(s string) upstream.LValue { return upstream.LString(s) }, func(b bool) upstream.LValue { return upstream.LBool(b) }, u.Close, false)
	f.Add([]byte{0, 5, 1, 13, 2, 21, 0, 2, 0, 0, 0, 5, 3, 3, 3, 4})
	f.Add([]byte{10, 5, 0, 5, 11, 5, 10, 2, 12, 5, 12, 0, 10, 0})
	f.Add([]byte{6, 5, 7, 13, 8, 21, 9, 29, 0, 61, 1, 84, 2, 92})
	f.Add([]byte{11, 5, 0, 5, 13, 5, 10, 0, 10, 2})
	churn := []byte{14, 5, 1, 5, 14, 0, 14, 2}
	for i := byte(15); i < 80; i++ {
		churn = append(churn, i, 5, i, 0)
	}
	f.Add(append(churn, 14, 5))
	f.Fuzz(func(t *testing.T, input []byte) {
		if len(input) > 384 {
			input = input[:384]
		}
		for _, sparse := range []bool{false, true} {
			order, common, err := runCandidate(string(input), sparse)
			if err != nil {
				t.Fatalf("candidate (sparse=%t, input=%x): %v", sparse, input, err)
			}
			baseOrder, baseCommon, err := runBaseline(string(input), sparse)
			if err != nil {
				t.Fatalf("baseline (sparse=%t, input=%x): %v", sparse, input, err)
			}
			compareTrace(t, "baseline order", order, baseOrder)
			compareTrace(t, "baseline values and metamethods", common, baseCommon)
			upOrder, upCommon, err := runUpstream(string(input), sparse)
			if err != nil {
				t.Fatalf("upstream (sparse=%t, input=%x): %v", sparse, input, err)
			}
			compareTrace(t, "upstream values and metamethods", common, upCommon)
			// Upstream never compacts hash history and puts sparse integers in the array.
			if !sparse {
				compareTrace(t, "upstream order", order, upOrder)
			}
		}
	})
}

func compareTrace(t *testing.T, name, got, want string) {
	t.Helper()
	if got == want {
		return
	}
	actual, expected := strings.Split(got, "\n"), strings.Split(want, "\n")
	for i := range min(len(actual), len(expected)) {
		if actual[i] != expected[i] {
			t.Fatalf("%s step %d: got %q, want %q", name, i+1, actual[i], expected[i])
		}
	}
	t.Fatalf("%s trace length: got %d, want %d", name, len(actual), len(expected))
}
