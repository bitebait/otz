-- Lua 5.1.5 string.format("%q") probes emit the case index and hex-encoded result separated by a tab.
-- Keep the order of addQuotedProbes. Regenerate with lua5.1 testdata/addquoted_probes.lua > testdata/addquoted_golden.txt.
local cases = {
  "", "plain", 'a"b', "a\\b", "a\nb", "a\rb", "a\0b", "\225\233", "\128\255", "\t\v\f", '\\"', "l1\r\nl2", '"; injected = true --', "x\\\ny", "\0\0", "\195\169",
}
for i, s in ipairs(cases) do
  local q = string.format("%q", s)
  local hex = {}
  for j = 1, #q do hex[j] = string.format("%02x", q:byte(j)) end
  print(i - 1 .. "\t" .. table.concat(hex))
end
