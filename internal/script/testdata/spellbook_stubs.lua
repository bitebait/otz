-- Synthetic spell entries repeat required levels to exercise the spellbook sort.
-- Both Lua runtimes use these stubs. For Lua 5.1.5, run lua5.1 -e 'ROOT="../../reference/3777/"' testdata/spellbook_harness.lua.
SPELLS = {}
local seed = 4242
for i = 0, 59 do
	seed = (seed * 16807) % 2147483647
	local level = (seed % 9) * 5 -- Level 0 is skipped. Other levels range from 5 to 40 in steps of 5.
	SPELLS[i] = {level = level, manapercent = (i % 4 == 0) and 7 or 0, mana = 20 + i, words = "exori " .. i, name = "Spell " .. i}
end
function getPlayerInstantSpellCount() return 60 end
function getPlayerInstantSpellInfo(cid, i)
	local s = SPELLS[i]
	return {level = s.level, manapercent = s.manapercent, mana = s.mana, words = s.words, name = s.name}
end
