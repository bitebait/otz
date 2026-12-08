// SPDX-License-Identifier: GPL-3.0-or-later

// Load the persisted values here. The World applies gameplay limits and defaults.

package persist

import (
	"errors"
	"fmt"
	"sort"

	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/position"
	"github.com/bitebait/otz/internal/tools"
)

// LoadPlayer loads a character by name, with the option to restrict the read to the preload fields.
func (s *store) LoadPlayer(name string, preLoad bool) (PlayerRecord, bool) {
	rec, found, err := s.ReadPlayer(name, preLoad)
	return rec, found && err == nil
}

// ReadPlayer reads a character by name and reports database failure separately from a lookup miss.
func (s *store) ReadPlayer(name string, preLoad bool) (PlayerRecord, bool, error) {
	s.nameChange.RLock()
	defer s.nameChange.RUnlock()
	d := s.db

	r, err := s.playerRow(name)
	if err != nil || r == nil {
		return PlayerRecord{}, false, err
	}
	rec, account, err := s.loadPlayerHeader(r)
	if err != nil {
		r.Close()
		return rec, true, err
	}

	s.cacheNameGUID(rec.GUID, r.String("name"))
	if preLoad {
		r.Close()
		return rec, true, nil
	}

	readPlayerFields(r, &rec)
	rankID := uint32(r.Int("rank_id"))
	nick := r.String("guildnick")
	r.Close()

	if err := s.loadPlayerGuild(d, &rec, rankID, nick, false); err != nil {
		return rec, true, err
	}
	rec.Password = account.Password
	if err := loadPlayerProgress(d, &rec); err != nil {
		return rec, true, err
	}
	if err := loadPlayerItems(d, &rec); err != nil {
		return rec, true, err
	}
	if err := s.loadPlayerStorage(d, &rec); err != nil {
		return rec, true, err
	}
	if err := s.loadPlayerVIP(d, &rec, s.canCacheNames()); err != nil {
		return rec, true, err
	}
	return rec, true, nil
}

func (s *store) playerRow(name string) (db.Result, error) {
	row, status, err := s.resolvePlayerName(s.db, name, tools.NameSourceInternal, AnyAccount, false)
	if err != nil || status != tools.NameFound {
		return nil, err
	}
	r, err := s.db.StoreQuery("SELECT "+playerColumns+" FROM `players` WHERE `id` = ? AND `account_id` = ? AND `world_id` = ? AND `deleted` = 0",
		row.GUID, row.accountID, s.cfg.WorldID)
	if r != nil && string(r.Blob("name")) != row.Name {
		r.Close()
		return nil, err
	}
	return r, err
}

const playerColumns = "`id`, `name`, `account_id`, `group_id`, `world_id`, `sex`, `vocation`, `experience`, `level`, " +
	"`maglevel`, `health`, `healthmax`, `blessings`, `mana`, `manamax`, `manaspent`, `soul`, `lookbody`, " +
	"`lookfeet`, `lookhead`, `looklegs`, `looktype`, `lookaddons`, `posx`, `posy`, `posz`, `cap`, " +
	"`lastlogin`, `lastlogout`, `lastip`, `conditions`, `skull`, `skulltime`, `guildnick`, `rank_id`, " +
	"`town_id`, `balance`, `stamina`, `direction`, `loss_experience`, `loss_mana`, `loss_skills`, " +
	"`loss_containers`, `loss_items`, `marriage`, `promotion`, `save`, `description`"

func (s *store) loadPlayerHeader(r db.Result) (PlayerRecord, Account, error) {
	accountID := uint32(r.Int("account_id"))
	if accountID < 1 {
		return PlayerRecord{}, Account{}, errors.New("player has no account ID")
	}
	account, err := readAccountHeader(s.db, accountID, false)
	if err != nil {
		return PlayerRecord{}, Account{}, err
	}
	if account.Number == 0 {
		return PlayerRecord{}, Account{}, fmt.Errorf("player account %d not found", accountID)
	}
	return PlayerRecord{
		Account:      account.Name,
		AccountID:    accountID,
		GroupID:      int32(r.Int("group_id")),
		GUID:         uint32(r.Int("id")),
		Name:         r.String("name"),
		PremiumDays:  int32(account.PremiumDays),
		SaveDisabled: int32(r.Int("save")) == 0,
	}, account, nil
}

func readPlayerFields(r db.Result, rec *PlayerRecord) {
	rec.Description = r.String("description")
	rec.Sex = uint16(r.Int("sex"))
	rec.Direction = position.Direction(int32(r.Int("direction")))
	rec.Level = uint32(r.Int("level"))
	rec.Experience = uint64(r.Int("experience"))
	rec.Soul = int32(r.Int("soul"))
	rec.Cap = float64(int32(r.Int("cap")))
	rec.Stamina = uint64(r.Int("stamina"))
	rec.Marriage = uint32(r.Int("marriage"))
	rec.Balance = uint64(r.Int("balance"))
	rec.Blessings = int16(r.Int("blessings"))
	if conditions := r.Blob("conditions"); len(conditions) != 0 {
		rec.Conditions = conditions
	}
	rec.Vocation = int32(r.Int("vocation"))
	rec.Promotion = uint32(r.Int("promotion"))
	rec.Health = int32(r.Int("health"))
	rec.HealthMax = int32(r.Int("healthmax"))
	rec.Mana = int32(r.Int("mana"))
	rec.ManaMax = int32(r.Int("manamax"))
	rec.MagLevel = uint32(r.Int("maglevel"))
	rec.ManaSpent = uint64(r.Int("manaspent"))
	rec.LookType = uint16(r.Int("looktype"))
	rec.LookHead = uint8(r.Int("lookhead"))
	rec.LookBody = uint8(r.Int("lookbody"))
	rec.LookLegs = uint8(r.Int("looklegs"))
	rec.LookFeet = uint8(r.Int("lookfeet"))
	rec.LookAddons = uint8(r.Int("lookaddons"))
	rec.Skull = enums.Skulls(int32(r.Int("skull")))
	rec.SkullTime = r.Int("skulltime")
	rec.TownID = uint32(r.Int("town_id"))
	rec.LossExperience = uint32(r.Int("loss_experience"))
	rec.LossMana = uint32(r.Int("loss_mana"))
	rec.LossSkills = uint32(r.Int("loss_skills"))
	rec.LossContainers = uint32(r.Int("loss_containers"))
	rec.LossItems = uint32(r.Int("loss_items"))
	rec.LoginPos = position.Position{X: uint16(r.Int("posx")), Y: uint16(r.Int("posy")), Z: uint16(r.Int("posz"))}
	rec.LastLogin = r.Int("lastlogin")
	rec.LastLogout = r.Int("lastlogout")
	rec.LastIP = uint32(r.Int("lastip"))
	rec.WorldID = int32(r.Int("world_id"))

}

// ErrGuildOtherWorld reports a rank whose guild belongs to another world. The
// legacy reader keeps such a link, so a load that dropped it would let the next
// save erase the rank.
var ErrGuildOtherWorld = errors.New("player rank belongs to a guild of another world")

// sameWorldOnly makes a guild outside the store's world an error; the legacy
// reader accepts any world.
func (s *store) loadPlayerGuild(d db.DB, rec *PlayerRecord, rankID uint32, nick string, sameWorldOnly bool) error {
	// A read error must not become empty data that the next save overwrites.
	if rankID > 0 {
		worldColumn := ""
		if sameWorldOnly {
			worldColumn = ", `guilds`.`world_id` AS `guildworld`"
		}
		r, err := d.StoreQuery("SELECT `guild_ranks`.`name` AS `rank`, `guild_ranks`.`guild_id` AS `guildid`, `guild_ranks`.`level` AS `level`, `guilds`.`name` AS `guildname`" + worldColumn + " FROM `guild_ranks`, `guilds` WHERE `guild_ranks`.`id` = " + u(rankID) + " AND `guild_ranks`.`guild_id` = `guilds`.`id` LIMIT 1")
		if err != nil {
			return err
		}
		if r != nil {
			if sameWorldOnly && r.Int("guildworld") != int64(s.cfg.WorldID) {
				r.Close()
				return fmt.Errorf("%w: rank %d", ErrGuildOtherWorld, rankID)
			}
			rec.GuildID = uint32(r.Int("guildid"))
			rec.GuildName = r.String("guildname")
			rec.GuildLevel = enums.GuildLevel(int32(r.Int("level")))
			rec.RankID = rankID
			rec.RankName = r.String("rank")
			rec.GuildNick = nick
			r.Close()

			g := u(rec.GuildID)
			r, err = d.StoreQuery("SELECT `id`, `guild_id`, `enemy_id` FROM `guild_wars` WHERE (`guild_id` = " + g + " OR `enemy_id` = " + g + ") AND `status` IN (1,4)")
			if err != nil {
				return err
			}
			if r != nil {
				forEach(r, func(r db.Result) {
					guild := uint32(r.Int("guild_id"))
					if rec.GuildID == guild {
						rec.Wars = append(rec.Wars, WarRecord{War: uint32(r.Int("id")), Type: enums.WAR_ENEMY, Guild: uint32(r.Int("enemy_id"))})
					} else {
						rec.Wars = append(rec.Wars, WarRecord{War: uint32(r.Int("id")), Type: enums.WAR_GUILD, Guild: guild})
					}
				})
			}
		}
	} else if s.conf().IngameGuildManagement {
		r, err := d.StoreQuery("SELECT `guild_id` FROM `guild_invites` WHERE `player_id` = " + u(rec.GUID))
		if err != nil {
			return err
		}
		if r != nil {
			forEach(r, func(r db.Result) { rec.GuildInvites = append(rec.GuildInvites, uint32(r.Int("guild_id"))) })
		}
	}

	return nil
}

func loadPlayerProgress(d db.DB, rec *PlayerRecord) error {
	r, err := d.StoreQuery("SELECT `skillid`, `value`, `count` FROM `player_skills` WHERE `player_id` = " + u(rec.GUID))
	if err != nil {
		return err
	}
	if r != nil {
		forEach(r, func(r db.Result) {
			id := int16(r.Int("skillid"))
			if id < int16(enums.SKILL_FIRST) || id > int16(enums.SKILL_LAST) {
				return
			}
			rec.Skills[id] = SkillRecord{Level: uint32(r.Int("value")), Tries: uint64(r.Int("count")), Present: true}
		})
	}

	r, err = d.StoreQuery("SELECT `player_id`, `name` FROM `player_spells` WHERE `player_id` = " + u(rec.GUID))
	if err != nil {
		return err
	}
	if r != nil {
		forEach(r, func(r db.Result) { rec.Spells = append(rec.Spells, r.String("name")) })
	}

	return nil
}

func loadPlayerItems(d db.DB, rec *PlayerRecord) error {
	var err error
	rec.Inventory, err = loadItems(d, "player_items", rec.GUID, func(pid int32) bool { return pid > 0 && pid < 11 })
	if err != nil {
		return err
	}

	rec.Depots, err = loadItems(d, "player_depotitems", rec.GUID, func(pid int32) bool { return pid >= 0 && pid < 100 })
	return err
}

func (s *store) loadPlayerStorage(d db.DB, rec *PlayerRecord) error {
	if !s.schema.playerKey.known {
		return errors.New("unknown player storage key schema")
	}
	r, err := d.StoreQuery("SELECT `key`, `value` FROM `player_storage` WHERE `player_id` = " + u(rec.GUID))
	if err != nil {
		return err
	}
	if r != nil {
		m := map[uint32]string{} // The last duplicate storage key wins.
		forEach(r, func(r db.Result) {
			if key, ok := storageKey(r, s.schema.playerKey); ok {
				m[key] = r.String("value")
			}
		})
		for k, v := range m {
			rec.Storage = append(rec.Storage, StorageEntry{Key: k, Value: v})
		}
		sort.Slice(rec.Storage, func(a, b int) bool { return rec.Storage[a].Key < rec.Storage[b].Key })
	}

	return nil
}

// cacheNames lets the read refresh the GUID name cache; a read that cannot hold the rename lock must not.
func (s *store) loadPlayerVIP(d db.DB, rec *PlayerRecord, cacheNames bool) error {
	var vq string
	if !s.conf().VIPListPerPlayer {
		vq = "SELECT v.`player_id` AS `vip`, p.`name`, p.`world_id` FROM `account_viplist` v JOIN `players` p ON p.`id` = v.`player_id` AND p.`deleted` = 0 WHERE v.`account_id` = " + u(rec.AccountID) + " AND v.`world_id` = " + s.worldID() + " ORDER BY v.`player_id`"
	} else {
		vq = "SELECT v.`vip_id` AS `vip`, p.`name`, p.`world_id` FROM `player_viplist` v JOIN `players` p ON p.`id` = v.`vip_id` AND p.`deleted` = 0 WHERE v.`player_id` = " + u(rec.GUID) + " ORDER BY v.`vip_id`"
	}
	r, err := d.StoreQuery(vq)
	if err != nil {
		return err
	}
	if r != nil {
		limit, limited := s.vipLimit(rec)
		vips := newVIPFilter(rec.GUID, limit, limited)
		worldID := int64(s.cfg.WorldID)
		forEach(r, func(r db.Result) {
			vid := uint32(r.Int("vip"))
			if cacheNames && r.Int("world_id") == worldID {
				s.mu.Lock()
				s.names[vid] = r.String("name")
				s.mu.Unlock()
			}
			vips.add(vid)
		})
		rec.VIP = vips.list
		sort.Slice(rec.VIP, func(a, b int) bool { return rec.VIP[a] < rec.VIP[b] })
	}
	return nil
}

type treeNode struct {
	rec  ItemRecord
	pid  int32
	kids []*treeNode
}

// loadItems reads descending sid to attach children by parent sid.
// Orphans are dropped and children end up in ascending sid, matching __internalAddThing.
func loadItems(d db.DB, table string, guid uint32, isRoot func(pid int32) bool) ([]ItemRecord, error) {
	r, err := d.StoreQuery("SELECT `pid`, `sid`, `itemtype`, `count`, `attributes` FROM `" + table + "` WHERE `player_id` = " + u(guid) + " ORDER BY `sid` DESC")
	if err != nil || r == nil {
		return nil, err
	}
	nodes := map[int32]*treeNode{}
	var sids []int32
	forEach(r, func(r db.Result) {
		sid := int32(r.Int("sid"))
		if _, dup := nodes[sid]; !dup {
			sids = append(sids, sid)
		}
		attrs := r.Blob("attributes")
		if len(attrs) == 0 {
			attrs = nil
		}
		nodes[sid] = &treeNode{
			pid: int32(r.Int("pid")),
			rec: ItemRecord{Slot: sid, ID: uint16(r.Int("itemtype")), Count: uint16(r.Int("count")), Attrs: attrs},
		}
	})
	sort.Slice(sids, func(a, b int) bool { return sids[a] < sids[b] })
	var roots []*treeNode
	for _, sid := range sids {
		n := nodes[sid]
		if isRoot(n.pid) {
			n.rec.Slot = n.pid
			roots = append(roots, n)
		} else if p, ok := nodes[n.pid]; ok {
			p.kids = append(p.kids, n)
		}
	}
	return itemRecords(roots), nil
}

// Each non-root has at most one parent, so cycles cannot be reached from roots.
func itemRecords(roots []*treeNode) []ItemRecord {
	type itemFrame struct {
		node *treeNode
		item *ItemRecord
	}
	out := make([]ItemRecord, len(roots))
	var stack []itemFrame
	for i, root := range roots {
		stack = append(stack, itemFrame{root, &out[i]})
		for len(stack) > 0 {
			frame := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			*frame.item = frame.node.rec
			if len(frame.node.kids) == 0 {
				continue
			}
			frame.item.Items = make([]ItemRecord, len(frame.node.kids))
			for j, child := range frame.node.kids {
				stack = append(stack, itemFrame{child, &frame.item.Items[j]})
			}
		}
	}
	return out
}
