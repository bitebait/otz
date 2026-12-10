-- SPDX-License-Identifier: GPL-3.0-or-later

NpcHandler = {}
events = ""

function NpcHandler:isInRange(cid)
	local pos = getThingPosition(cid)
	local distance = pos and math.abs(pos.x - 100) or -1
	return distance ~= -1 and distance <= self.talkRadius
end

function NpcHandler:onWalkAway(cid)
	local message = ("walk:|PLAYER|;"):gsub("|PLAYER|", getCreatureName(cid))
	events = events .. message
	self.focuses[cid] = nil
end

function NpcHandler:onThink()
	for cid in pairs(self.focuses) do
		if self:isInRange(cid) then
			events = events .. getCreatureName(cid) .. ";"
		else
			self:onWalkAway(cid)
		end
	end
end

function NpcHandler:onCreatureDisappear(cid)
	assert(self.focuses[cid] and isCreature(cid))
	events = events .. "leave:" .. getCreatureName(cid) .. ";"
	self.focuses[cid] = nil
end
