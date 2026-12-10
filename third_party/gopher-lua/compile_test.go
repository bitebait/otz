package lua

import (
	"strings"
	"testing"

	"github.com/yuin/gopher-lua/parse"
)

func BenchmarkCompileNestedFunctions(b *testing.B) {
	const source = `
local prefix = "hello"
local function decorate(s)
	if s ~= "" then
		return prefix .. string.upper(s)
	end
	return prefix
end
return decorate(" lua"), decorate("")
`
	chunk, err := parse.Parse(strings.NewReader(source), "benchmark.lua")
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := Compile(chunk, "benchmark.lua"); err != nil {
			b.Fatal(err)
		}
	}
}
