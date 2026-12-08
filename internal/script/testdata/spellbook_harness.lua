dofile("testdata/spellbook_stubs.lua")
function doShowTextDialog(cid, id, str) io.write(str) end
dofile(ROOT .. "data/actions/scripts/other/spellbook.lua")
onUse(1, {itemid = 2175}, {x = 1, y = 1, z = 7}, nil, {x = 1, y = 1, z = 7})
