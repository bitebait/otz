// SPDX-License-Identifier: GPL-3.0-or-later

package world

import "github.com/bitebait/otz/internal/enums"

var cancelTexts = map[enums.ReturnValue]string{
	enums.RET_DESTINATIONOUTOFREACH:                       "Destination is out of reach.",
	enums.RET_NOTMOVEABLE:                                 "You cannot move this object.",
	enums.RET_DROPTWOHANDEDITEM:                           "Drop the double-handed object first.",
	enums.RET_BOTHHANDSNEEDTOBEFREE:                       "Both hands need to be free.",
	enums.RET_CANNOTBEDRESSED:                             "You cannot dress this object there.",
	enums.RET_PUTTHISOBJECTINYOURHAND:                     "Put this object in your hand.",
	enums.RET_PUTTHISOBJECTINBOTHHANDS:                    "Put this object in both hands.",
	enums.RET_CANONLYUSEONEWEAPON:                         "You may use only one weapon.",
	enums.RET_TOOFARAWAY:                                  "Too far away.",
	enums.RET_FIRSTGODOWNSTAIRS:                           "First go downstairs.",
	enums.RET_FIRSTGOUPSTAIRS:                             "First go upstairs.",
	enums.RET_NOTENOUGHCAPACITY:                           "This object is too heavy for you to carry.",
	enums.RET_CONTAINERNOTENOUGHROOM:                      "You cannot put more objects in this container.",
	enums.RET_NEEDEXCHANGE:                                "There is not enough room.",
	enums.RET_NOTENOUGHROOM:                               "There is not enough room.",
	enums.RET_CANNOTPICKUP:                                "You cannot take this object.",
	enums.RET_CANNOTTHROW:                                 "You cannot throw there.",
	enums.RET_THEREISNOWAY:                                "There is no way.",
	enums.RET_THISISIMPOSSIBLE:                            "This is impossible.",
	enums.RET_PLAYERISPZLOCKED:                            "You cannot enter a protection zone after attacking another player.",
	enums.RET_PLAYERISNOTINVITED:                          "You are not invited.",
	enums.RET_CREATUREDOESNOTEXIST:                        "Creature does not exist.",
	enums.RET_DEPOTISFULL:                                 "You cannot put more items in this depot.",
	enums.RET_CANNOTUSETHISOBJECT:                         "You cannot use this object.",
	enums.RET_PLAYERWITHTHISNAMEISNOTONLINE:               "A player with this name is not online.",
	enums.RET_NOTREQUIREDLEVELTOUSERUNE:                   "You do not have the required magic level to use this rune.",
	enums.RET_YOUAREALREADYTRADING:                        "You are already trading.",
	enums.RET_THISPLAYERISALREADYTRADING:                  "This player is already trading.",
	enums.RET_YOUMAYNOTLOGOUTDURINGAFIGHT:                 "You may not logout during or immediately after a fight!",
	enums.RET_DIRECTPLAYERSHOOT:                           "You are not allowed to shoot directly on players.",
	enums.RET_NOTENOUGHLEVEL:                              "You do not have enough level.",
	enums.RET_NOTENOUGHMAGICLEVEL:                         "You do not have enough magic level.",
	enums.RET_NOTENOUGHMANA:                               "You do not have enough mana.",
	enums.RET_NOTENOUGHSOUL:                               "You do not have enough soul.",
	enums.RET_YOUAREEXHAUSTED:                             "You are exhausted.",
	enums.RET_CANONLYUSETHISRUNEONCREATURES:               "You can only use this rune on creatures.",
	enums.RET_PLAYERISNOTREACHABLE:                        "Player is not reachable.",
	enums.RET_CREATUREISNOTREACHABLE:                      "Creature is not reachable.",
	enums.RET_ACTIONNOTPERMITTEDINPROTECTIONZONE:          "This action is not permitted in a protection zone.",
	enums.RET_YOUMAYNOTATTACKTHISPLAYER:                   "You may not attack this player.",
	enums.RET_YOUMAYNOTATTACKTHISCREATURE:                 "You may not attack this creature.",
	enums.RET_YOUMAYNOTATTACKAPERSONINPROTECTIONZONE:      "You may not attack a person in a protection zone.",
	enums.RET_YOUMAYNOTATTACKAPERSONWHILEINPROTECTIONZONE: "You may not attack a person while you are in a protection zone.",
	enums.RET_YOUCANONLYUSEITONCREATURES:                  "You can only use it on creatures.",
	enums.RET_TURNSECUREMODETOATTACKUNMARKEDPLAYERS:       "Turn secure mode off if you really want to attack unmarked players.",
	enums.RET_YOUNEEDPREMIUMACCOUNT:                       "You need a premium account.",
	enums.RET_YOUNEEDTOLEARNTHISSPELL:                     "You need to learn this spell first.",
	enums.RET_YOURVOCATIONCANNOTUSETHISSPELL:              "Your vocation cannot use this spell.",
	enums.RET_YOUNEEDAWEAPONTOUSETHISSPELL:                "You need to equip a weapon to use this spell.",
	enums.RET_PLAYERISPZLOCKEDLEAVEPVPZONE:                "You cannot leave a pvp zone after attacking another player.",
	enums.RET_PLAYERISPZLOCKEDENTERPVPZONE:                "You cannot enter a pvp zone after attacking another player.",
	enums.RET_ACTIONNOTPERMITTEDINANOPVPZONE:              "This action is not permitted in a safe zone.",
	enums.RET_YOUCANNOTLOGOUTHERE:                         "You cannot logout here.",
	enums.RET_YOUNEEDAMAGICITEMTOCASTSPELL:                "You need a magic item to cast this spell.",
	enums.RET_CANNOTCONJUREITEMHERE:                       "You cannot conjure items here.",
	enums.RET_YOUNEEDTOSPLITYOURSPEARS:                    "You need to split your spears first.",
	enums.RET_NAMEISTOOAMBIGUOUS:                          "Name is too ambiguous.",
	enums.RET_CANONLYUSEONESHIELD:                         "You may use only one shield.",
	enums.RET_YOUARENOTTHEOWNER:                           "You are not the owner.",
	enums.RET_YOUMAYNOTCASTAREAONBLACKSKULL:               "You may not cast area spells while you have a black skull.",
	enums.RET_TILEISFULL:                                  "You cannot add more items on this tile.",
	enums.RET_YOUHAVETOWAIT:                               "Sorry, you have to wait.",
}

// CancelMessage returns the client-facing message for a game return value.
func CancelMessage(rv enums.ReturnValue) (text string, ok bool) {
	if rv == enums.RET_DONTSHOWMESSAGE {
		return "", false
	}
	if s, found := cancelTexts[rv]; found {
		return s, true
	}
	return "Sorry, not possible.", true
}
