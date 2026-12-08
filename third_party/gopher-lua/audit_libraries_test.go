package lua

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAuditLibraryIO(t *testing.T) {
	L := NewState()
	defer L.Close()

	input := filepath.Join(t.TempDir(), "input")
	output := filepath.Join(t.TempDir(), "output")
	longLine := strings.Repeat("a", 5000)
	if err := os.WriteFile(input, []byte(longLine+"\r\n\nend"), 0600); err != nil {
		t.Fatal(err)
	}
	L.SetGlobal("input", LString(input))
	L.SetGlobal("output", LString(output))
	if err := L.DoString(`
		local expected = string.rep("a", 5000)
		local f = assert(io.open(input, "rb"))
		local lines = f:lines()
		assert(lines() == expected and lines() == "" and lines() == "end")
		assert(lines() == nil and f:close())
		lines = io.lines(input)
		assert(lines() == expected and lines() == "" and lines() == "end")
		assert(lines() == nil)

		f = assert(io.open(input, "rb"))
		assert(f:read(0) == "" and f:read(1) == "a")
		assert(#f:read(-1) == 5005 and f:read(0) == nil)
		assert(f:seek("set", 0))
		assert(#f:read(8192) == 5006 and f:read(1) == nil)
		assert(f:close())

		local function readOutput()
			local r = assert(io.open(output, "rb"))
			local s = r:read("*a")
			assert(r:close())
			return s
		end
		f = assert(io.open(output, "wb"))
		assert(f:setvbuf("line", 64))
		assert(f:write("first") and readOutput() == "")
		assert(f:write(" line\nsecond") and readOutput() == "first line\n")
		assert(f:setvbuf("no") and readOutput() == "first line\nsecond")
		assert(f:write(" line") and f:close())
		assert(readOutput() == "first line\nsecond line")
	`); err != nil {
		t.Fatal(err)
	}
}

func TestAuditLibraryLocalsAndTime(t *testing.T) {
	L := NewState()
	defer L.Close()
	if err := L.DoString(`
		local x = 42
		for _, i in ipairs({0, -1}) do
			assert(debug.getlocal(1, i) == nil)
			assert(debug.setlocal(1, i, 0) == nil)
		end
		assert(x == 42)
		for _, field in ipairs({"year", "month", "day"}) do
			local date = {year = 2026, month = 11, day = 29}
			assert(type(os.time(date)) == "number")
			date[field] = nil
			local ok, err = pcall(os.time, date)
			assert(not ok and string.find(err, "field '" .. field .. "' missing in date table", 1, true))
		end
		assert(os.difftime(100) == 100)
		assert(os.difftime(10.9, 4.1) == 6)
	`); err != nil {
		t.Fatal(err)
	}
}

func TestAuditLibraryRandomSeedIsLocal(t *testing.T) {
	first := NewState()
	defer first.Close()
	second := NewState()
	defer second.Close()
	for _, probe := range []struct {
		state *LState
		chunk string
	}{
		{first, `math.randomseed(37); a, b = math.random(), math.random(1, 10); math.randomseed(37)`},
		{second, `math.randomseed(71); assert(math.random(1, 1) == 1)`},
		{first, `assert(a == math.random() and b == math.random(1, 10))`},
	} {
		if err := probe.state.DoString(probe.chunk); err != nil {
			t.Fatal(err)
		}
	}
}
