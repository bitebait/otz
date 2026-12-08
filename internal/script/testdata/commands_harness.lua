-- Runs the datapack commands script under Lua 5.1.5 using the command list exported by the Go server.
-- Run from internal/script.
--   lua5.1 -e 'ROOT="../../reference/3777/"' testdata/commands_harness.lua > testdata/commands_golden.txt
dofile(ROOT .. "data/lib/011-string.lua")
function getBooleanFromString(input) -- data/lib/050-function.lua:467
	local tmp = type(input)
	if(tmp == 'boolean') then return input end
	if(tmp == 'number') then return input > 0 end
	local str = string.lower(tostring(input))
	return (str == "yes" or str == "true" or (tonumber(str) ~= nil and tonumber(str) > 0))
end
LIST = dofile("testdata/commands_list.lua")
function getTalkActionList() return LIST end
function getPlayerAccess() return 5 end
function getConfigValue() return true end -- ingameGuildManagement = true (config.lua.dist:133)
function doShowTextDialog(cid, id, str) io.write(str) end
dofile(ROOT .. "data/talkactions/scripts/commands.lua")
onSay(1, "/commands", "", 1)
