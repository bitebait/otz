local cases = {}

function cases.npc()
	assert(string.gsub("Custo TAG", "TAG", "X%a") == "Custo Xa")
	assert(string.gsub("ab", "(a)b", "%%:%0:%1:%-") == "%:ab:a:-")
	assert(string.gsub("x", "x", "end%") == "end\000")
	assert(string.gsub("x", "x", "%\000a") == "\000a")
	assert(not pcall(string.gsub, "ab", "(a)b", "%2"))
end

function cases.npcOriginal()
	dofile("../../reference/3777/data/npc/lib/npcsystem/npchandler.lua")
	assert(NpcHandler:parseMessage("Custo TAG", {TAG = "X%a"}) == "Custo Xa")
end

function cases.expandOriginal()
	dofile("../../reference/3777/data/lib/011-string.lua")
	ExpandValue = true
	local ok, err = pcall(string.expand, "A$ExpandValue")
	assert(not ok and string.find(err, "invalid replacement value (a boolean)", 1, true))
	ExpandValue = false
	assert(string.expand("A$ExpandValue$ExpandMissing") == "A$ExpandValue$ExpandMissing")
	ExpandValue = 42
	assert(string.expand("A$ExpandValue") == "A42")
end

function cases.expand()
	local ok, err = pcall(string.gsub, "x", "x", function() return true end)
	assert(not ok and string.find(err, "invalid replacement value (a boolean)", 1, true))
	assert(not pcall(string.gsub, "x", "x", {x = {}}))
	assert(string.gsub("x", "x", {x = false}) == "x")
	assert(string.gsub("x", "x", {x = 42}) == "42")
end

function cases.byte()
	assert(select("#", string.byte("AB")) == 1 and string.byte("AB") == 65)
	assert(select("#", string.byte("AB", 1, nil)) == 1)
	assert(select("#", string.byte("AB", -3)) == 0)
	assert(select("#", string.byte("AB", 0)) == 0)
	assert(select("#", string.byte("")) == 0)
	local first, last = ("A\255"):byte(-2, -1)
	assert(first == 65 and last == 255)
end

function cases.match()
	assert(select("#", string.match("abc", "z")) == 1 and string.match("abc", "z") == nil)
	assert(select("#", string.match("abc", "a", 5)) == 1)
	assert(("abc"):match("(b)") == "b")
end

function cases.find()
	local first, last = string.find("abc", "", 3)
	assert(first == 3 and last == 2)
	first, last = ("abc"):find("", -1, true)
	assert(first == 3 and last == 2)
	first, last = ("abc"):find("", 6)
	assert(first == 4 and last == 3)
	first, last = ("abc"):find("", -9)
	assert(first == 1 and last == 0)
	assert(("abc"):find("x", 6, true) == nil)
	assert(not pcall(string.find, "abc", "", {}))
end

local function checkTime(month, day, hour, min, daylight, standard)
	local t = {year = 2020, month = month, day = day, hour = hour, min = min, isdst = true}
	assert(os.time(t) == daylight)
	t.isdst = false
	assert(os.time(t) == standard)
	t.isdst = 0
	assert(os.time(t) == daylight)
end

function cases.isdst()
	checkTime(11, 1, 1, 30, 1604208600, 1604212200)
	checkTime(3, 8, 2, 30, 1583649000, 1583652600)
	checkTime(1, 15, 12, 0, 1579104000, 1579107600)
	checkTime(7, 15, 12, 0, 1594828800, 1594832400)
	local repeated = {year = 2020, month = 11, day = 1, hour = 1, min = 30}
	assert(os.time(setmetatable(repeated, {__index = {isdst = false}})) == 1604212200)
	assert(os.time({year = 2020, month = 7, day = 15}) == 1594828800)
end

function cases.isdstHalfHour()
	checkTime(4, 5, 1, 45, 1586011500, 1586013300)
end

function cases.isdstUTC()
	checkTime(1, 15, 12, 0, 1579086000, 1579089600)
end

function runLibraryCase(name)
	cases[name]()
end
