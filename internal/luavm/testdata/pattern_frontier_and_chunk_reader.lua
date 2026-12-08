local function eq(actual, expected)
    assert(actual == expected, "expected " .. tostring(expected) .. ", got " .. tostring(actual))
end

function testFrontierClasses()
    for _, ch in ipairs({"a", "b", "-", "c"}) do
        local first, last = string.find(ch, "%f[a-b-c]")
        eq(first, 1)
        eq(last, 0)
        eq(string.match(ch, "[a-b-c]"), ch)
    end
    eq(string.find("d", "%f[a-b-c]"), nil)
    eq(string.find("ab", "%f[a-b-c]", 2), nil)
    eq(string.find(" ", "%f[^a-b-c]"), nil)
    eq(string.find("a ", "%f[^a-b-c]"), 2)
    eq(string.find("]", "%f[]a-b]"), 1)
    eq(string.find("5", "%f[%d-]"), 1)
    eq(string.find("-", "%f[%d-]"), 1)
    eq(string.find("$", "%f[!-%d]"), 1)
    eq(string.find("d", "%f[!-%d]"), 1)
    eq(string.find("3", "%f[!-%d]"), nil)
end

function testLoadReaderSource()
    local function check(name, prefix)
        local parts = {"local function inner(t)\n", "return t.x\nend\nreturn inner()"}
        local i = 0
        local fn = assert(load(function()
            i = i + 1
            return parts[i]
        end, name))
        local seen
        local ok, err = xpcall(fn, function(message)
            seen = message
            return message
        end)
        eq(ok, false)
        eq(seen, prefix .. ":2: attempt to index local 't' (a nil value)")
        eq(err, seen)
    end
    check("@name.lua", "name.lua")
    check("my chunk", '[string "my chunk"]')
    check("=literal", "literal")
    check("@", "")
    check(nil, "(load)")
end
