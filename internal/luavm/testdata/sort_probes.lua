-- Probes table.sort tie ordering and behavior with non-strict comparators.
-- Regenerate tab-separated case results with lua5.1 testdata/sort_probes.lua > testdata/sort_golden.txt.
local seed = 12345
local function rnd(n)
  seed = (seed * 16807) % 2147483647
  return (seed % n) + 1
end

local function ids(t)
  local o = {}
  for i = 1, #t do
    local v = t[i]
    if type(v) == "table" then v = v.id end
    o[#o + 1] = tostring(v)
  end
  return table.concat(o, " ")
end

local function records(n, keys)
  local t = {}
  for i = 1, n do t[i] = { k = rnd(keys), id = i } end
  return t
end

-- Compare whether the operation failed because the local-variable error text differs between Lua 5.1 and gopher-lua.
local function norm(err)
  err = tostring(err)
  if err:find("attempt to index", 1, true) then return "INDEX-NIL" end
  return err
end

local sizes = { 2, 3, 4, 5, 6, 7, 8, 10, 13, 16, 21, 33, 50, 64, 100, 257 }

-- Equal keys under a strict ascending comparator.
for _, n in ipairs(sizes) do
  local t = records(n, 4)
  table.sort(t, function(a, b) return a.k < b.k end)
  print("asc4/" .. n, ids(t))
end

-- Equal keys under a strict descending comparator.
for _, n in ipairs(sizes) do
  local t = records(n, 3)
  table.sort(t, function(a, b) return a.k > b.k end)
  print("desc3/" .. n, ids(t))
end

-- All keys compare equal.
for _, n in ipairs({ 2, 3, 5, 9, 17, 40 }) do
  local t = records(n, 1)
  table.sort(t, function(a, b) return a.k < b.k end)
  print("same/" .. n, ids(t))
end

-- A non-strict comparator may finish or raise "invalid order function for sorting".
for _, n in ipairs({ 2, 3, 4, 5, 6, 8, 10, 15, 20, 40 }) do
  local t = records(n, 3)
  local ok, err = pcall(table.sort, t, function(a, b) return a.k <= b.k end)
  print("le/" .. n, tostring(ok), norm(err), ids(t))
end
for _, n in ipairs({ 3, 5, 10, 30 }) do
  local t = records(n, 2)
  local ok, err = pcall(table.sort, t, function(a, b) return a.k >= b.k end)
  print("ge/" .. n, tostring(ok), norm(err), ids(t))
end

-- Comparators that always return true or always return false.
for _, n in ipairs({ 2, 3, 6, 12 }) do
  local t = records(n, 5)
  local ok, err = pcall(table.sort, t, function() return true end)
  print("true/" .. n, tostring(ok), tostring(err), ids(t))
  t = records(n, 5)
  ok, err = pcall(table.sort, t, function() return false end)
  print("false/" .. n, tostring(ok), tostring(err), ids(t))
end

-- Default comparisons for numbers and strings.
do
  local t = {}
  for i = 1, 40 do t[i] = rnd(9) end
  table.sort(t)
  print("num", ids(t))
  t = { "b", "a", "B", "A", "ab", "a ", "", "\255", "é", "a\0b", "a" }
  table.sort(t)
  local o = {}
  for i = 1, #t do
    local hex = {}
    for j = 1, #t[i] do hex[j] = string.format("%02x", t[i]:byte(j)) end
    o[i] = "<" .. table.concat(hex) .. ">"
  end
  print("str", table.concat(o, " "))
  t = { 3, 1, 2 }
  table.sort(t, nil)
  print("nilfn", ids(t))
  t = {}
  table.sort(t)
  print("empty", #t)
  t = { 5 }
  table.sort(t)
  print("one", ids(t))
end

-- Mixed types and missing __lt metamethods produce errors without source positions.
for _, case in ipairs({
  { 1, "a", 2 }, { "a", 1 }, { {}, {} }, { true, false }, { 1, nil }, { {}, 1 },
}) do
  local ok, err = pcall(table.sort, case)
  print("cmp/" .. #case, tostring(ok), tostring(err))
end

-- Compare operands that share a less-than metamethod.
do
  local mt = {}
  mt.__lt = function(a, b) return a.v < b.v end
  local t = {}
  for i = 1, 20 do t[i] = setmetatable({ v = rnd(5), id = i }, mt) end
  table.sort(t)
  print("lt", ids(t))
  local ok, err = pcall(table.sort, { setmetatable({ v = 1 }, mt), setmetatable({ v = 2 }, { __lt = mt.__lt }) })
  print("lt2", tostring(ok), tostring(err))
end

-- The comparator error propagates unchanged and leaves the table partially sorted.
do
  local t = { 5, 3, 9, 1, 7 }
  local n = 0
  local ok, err = pcall(table.sort, t, function(a, b)
    n = n + 1
    if n == 4 then error("boom", 0) end
    return a < b
  end)
  print("err", tostring(ok), tostring(err), ids(t))
end

-- Commands sort byte-ordered names by descending access level. Spellbook entries sort by ascending required level.
do
  local words = {}
  local access = { 1, 2, 3, 5, 5, 2, 1, 1, 3, 4 }
  for i = 1, 69 do words[i] = { id = string.format("w%02d", i), k = access[(i * 7) % #access + 1] } end
  table.sort(words, function(a, b) return a.k > b.k end)
  print("commands", ids(words))
  local sp = {}
  for i = 1, 45 do sp[i] = { id = i, k = (i * 5) % 7 } end
  table.sort(sp, function(a, b) return a.k < b.k end)
  print("spellbook", ids(sp))
end

-- Mutation inside the comparator leaves previously read values intact.
do
  local t = { 4, 2, 3, 1 }
  local first = true
  table.sort(t, function(a, b)
    if first then first = false; t[1] = 99 end
    return a < b
  end)
  print("mut", ids(t))
end
