-- SPDX-License-Identifier: GPL-3.0-or-later
-- Run the same probe under Lua 5.1.5 and the Go Lua VM.
assert(rawget(_G, "__tfs_pow") == nil)
for k in pairs(_G) do assert(k ~= "__tfs_pow") end
local f = assert(loadstring("return 0.9 ^ 5", "=c"))
local i = debug.getinfo(f, "Suf")
assert(i.what == "main" and i.source == "=c" and i.short_src == "c")
assert(i.nups == 0 and i.linedefined == 0 and i.lastlinedefined == 0 and i.func == f)
local expected = 0.59049000000000007
assert(f() == expected)
_G.__tfs_pow = function() error("global lida") end
assert(f() == expected)
setfenv(f, {})
assert(f() == expected)
local __tfs_pow = false
assert(0.9 ^ 5 == expected and __tfs_pow == false)
assert("\000pow" == string.char(0) .. "pow") -- The internal marker may occur inside a literal.

local function apply(value)
    return value ^ 2
end
local obj = setmetatable({}, {__pow = function(a, b)
    local caller = debug.getinfo(2, "fS")
    assert(caller.func == apply and caller.what == "Lua" and b == 2)
    return 7, 8
end})
local x, y = apply(obj)
assert(x == 7 and y == nil)

local function checkError(src, expected)
    local ok, err = pcall(assert(loadstring(src, "=c")))
    assert(not ok and err == expected, tostring(err))
end
checkError("local x = 2; return nil ^ x", "c:1: attempt to perform arithmetic on a nil value")
checkError("return (nil).foo", "c:1: attempt to index a nil value")
