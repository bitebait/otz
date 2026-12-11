// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/enums"
)

// SavePlayer commits the character changes according to the selected save depth and persistence flags.
func (s *store) SavePlayer(rec *PlayerRecord, preSave, shallow bool) bool {
	s.nameChange.RLock()
	defer s.nameChange.RUnlock()
	if preSave {
		preSavePlayer(rec, s.cfg)
	}

	scope := s.db.NewScope()
	save, err := playerSaveFlag(scope, rec.GUID, nil, false)
	mode := playerSaveModeFor(rec, save, shallow)
	if err != nil || rec.RequireItemSave && mode != playerSaveFull {
		return false
	}

	storage := s.schema.playerKey
	reconcile := false
	if mode == playerSaveFull {
		owners := [...]storageOwner{storage.owner(int64(rec.GUID))}
		if err := storage.coordinator.lock(context.Background(), owners[:]); err != nil {
			return false
		}
		defer storage.coordinator.unlock(owners[:])
		if storage.checkSnapshot(rec.Storage) != nil {
			return false
		}
		reconcile = storage.reconcileAuxiliary(int64(rec.GUID), rec.Storage)
	}
	if reconcile && storage.legacyBase {
		return false
	}
	tx, err := beginStorageSave(scope, reconcile)
	if err != nil {
		return false
	}
	defer tx.Rollback()
	var changes storageChanges
	err = savePlayer(tx, rec, mode, s.cfg, storage, &changes)
	return finishStorageSave(tx, storage.coordinator, changes, err)
}

func preSavePlayer(rec *PlayerRecord, cfg Config) {
	if rec.Health > 0 {
		return
	}
	if rec.Skull == enums.SKULL_BLACK {
		cfg = cfg.current()
		rec.Health = cfg.BlackSkullDeathHealth
		rec.Mana = cfg.BlackSkullDeathMana
		return
	}
	rec.Health = rec.HealthMax
	rec.Mana = rec.ManaMax
}

// SavePlayers commits two distinct saving characters in one transaction.
func (s *store) SavePlayers(first, second *PlayerRecord) bool {
	if !first.Saving || !second.Saving || first.GUID == second.GUID {
		return false
	}
	s.nameChange.RLock()
	defer s.nameChange.RUnlock()
	// Locks follow GUID order; writes keep the caller order because the VIP list is per account.
	low, high := first, second
	if low.GUID > high.GUID {
		low, high = high, low
	}
	storage := s.schema.playerKey
	owners := [...]storageOwner{storage.owner(int64(low.GUID)), storage.owner(int64(high.GUID))}
	if err := storage.coordinator.lock(context.Background(), owners[:]); err != nil {
		return false
	}
	defer storage.coordinator.unlock(owners[:])
	if storage.checkSnapshot(first.Storage) != nil || storage.checkSnapshot(second.Storage) != nil {
		return false
	}
	reconcile := storage.reconcileAuxiliary(int64(first.GUID), first.Storage) ||
		storage.reconcileAuxiliary(int64(second.GUID), second.Storage)
	if reconcile && storage.legacyBase {
		return false // refuse before the first player's numeric rows reach a non-transactional base
	}
	tx, err := beginStorageSave(s.db.NewScope(), reconcile)
	if err != nil {
		return false
	}
	defer tx.Rollback()
	for _, p := range [...]*PlayerRecord{low, high} {
		save, err := playerSaveFlag(tx, p.GUID, nil, tx.Engine() == db.EngineMySQL)
		if err != nil || !save {
			return false
		}
	}
	var changes storageChanges
	err = savePlayer(tx, first, playerSaveFull, s.cfg, storage, &changes)
	if err == nil {
		err = savePlayer(tx, second, playerSaveFull, s.cfg, storage, &changes)
	}
	return finishStorageSave(tx, storage.coordinator, changes, err)
}

var errPlayerRowNotFound = errors.New("player row not found")

func playerSaveFlag(d db.DB, guid uint32, world *int32, lock bool) (bool, error) {
	q := "SELECT `save` FROM `players` WHERE `id` = " + u(guid)
	var args []any
	if world != nil {
		if d.Engine() == db.EngineMySQL {
			// Typed integers in decimal keep this fixed read on the text protocol.
			q += " AND `world_id` = " + i(*world)
		} else {
			q = "SELECT `save` FROM `players` WHERE `id` = ? AND `world_id` = ?"
			args = []any{guid, *world}
		}
	}
	q += " LIMIT 1"
	if lock {
		q += " FOR UPDATE"
	}
	r, err := d.StoreQuery(q, args...)
	if err != nil {
		return false, err
	}
	if r == nil {
		return false, errPlayerRowNotFound
	}
	defer r.Close()
	return int32(r.Int("save")) != 0, nil // getDataInt narrows to int32 before converting to bool.
}

type playerSaveMode uint8

const (
	playerSaveLogin playerSaveMode = iota
	playerSaveShallow
	playerSaveFull
)

// PlayerSaveMode lets callers choose how much character state to persist.
type PlayerSaveMode uint8

const (
	PlayerSaveDefault PlayerSaveMode = iota
	PlayerSaveFull
	PlayerSaveShallow
)

func playerSaveModeFor(rec *PlayerRecord, save, shallow bool) playerSaveMode {
	if !save || !rec.Saving {
		return playerSaveLogin
	}
	if rec.Mode == PlayerSaveShallow || rec.Mode == PlayerSaveDefault && shallow {
		return playerSaveShallow
	}
	return playerSaveFull
}

func (mode playerSaveMode) childTables(cfg Config, storage storageSchema) []string {
	if mode == playerSaveLogin {
		return nil
	}
	tables := []string{"player_skills"}
	if mode == playerSaveFull {
		tables = append(tables, "player_spells", "player_items", "player_depotitems", storage.base.name)
		if storage.text.name != "" {
			tables = append(tables, storage.text.name)
		}
		if cfg.IngameGuildManagement {
			tables = append(tables, "guild_invites")
		}
		if cfg.VIPListPerPlayer {
			tables = append(tables, "player_viplist")
		} else {
			tables = append(tables, "account_viplist")
		}
	}
	return tables
}

func savePlayer(tx db.Tx, rec *PlayerRecord, mode playerSaveMode, cfg Config, storage storageSchema, changes *storageChanges) error {
	guid := int64(rec.GUID)
	if mode == playerSaveLogin {
		q, args := loginUpdate(tx, rec)
		_, err := tx.Exec(q, args...)
		return err
	}
	if err := savePlayerFields(tx, rec, guid, cfg); err != nil {
		return err
	}
	if err := savePlayerSkills(tx, rec, guid); err != nil || mode == playerSaveShallow {
		return err
	}
	if err := savePlayerSpells(tx, guid, rec.Spells); err != nil {
		return err
	}
	if err := savePlayerItems(tx, rec, guid); err != nil {
		return err
	}
	if err := storage.save(tx, guid, rec.Storage, changes); err != nil {
		return err
	}
	if cfg.current().IngameGuildManagement {
		if err := savePlayerGuildInvites(tx, guid, rec.GuildInvites); err != nil {
			return err
		}
	}
	return savePlayerVIP(tx, rec, guid, cfg)
}

// loginUpdate returns the login-only UPDATE. MySQL gets typed integers in decimal, so the driver
// sends it as one text command instead of prepare, execute and close.
func loginUpdate(tx db.Tx, rec *PlayerRecord) (string, []any) {
	if tx.Engine() == db.EngineMySQL {
		return "UPDATE `players` SET `lastlogin` = " + itoa64(rec.LastLogin) + ", `lastip` = " + u(rec.LastIP) +
			" WHERE `id` = " + u(rec.GUID) + tx.UpdateLimiter(), nil
	}
	return playerUpdate + playerUpdateWhere + tx.UpdateLimiter(), []any{rec.LastLogin, int64(rec.LastIP), int64(rec.GUID)}
}

const playerUpdate = "UPDATE `players` SET `lastlogin` = ?, `lastip` = ?"
const playerUpdateWhere = " WHERE `id` = ?"

func savePlayerFields(tx db.Tx, rec *PlayerRecord, guid int64, cfg Config) error {
	var set strings.Builder
	set.Grow(768) // Size for the full UPDATE, including optional columns and the MySQL limit.
	set.WriteString(playerUpdate)
	args := make([]any, 0, 44)
	args = append(args, rec.LastLogin, int64(rec.LastIP))
	add := func(col string, v any) {
		set.WriteString(", `")
		set.WriteString(col)
		set.WriteString("` = ?")
		args = append(args, v)
	}
	level := rec.Level
	if level < 1 {
		level = 1
	}
	add("level", int64(level))
	add("group_id", int64(rec.GroupID))
	add("health", int64(rec.Health))
	add("healthmax", int64(rec.HealthMax))
	add("experience", sqlUint64(rec.Experience))
	add("lookbody", int64(rec.LookBody))
	add("lookfeet", int64(rec.LookFeet))
	add("lookhead", int64(rec.LookHead))
	add("looklegs", int64(rec.LookLegs))
	add("looktype", int64(rec.LookType))
	add("lookaddons", int64(rec.LookAddons))
	add("maglevel", int64(rec.MagLevel))
	add("mana", int64(rec.Mana))
	add("manamax", int64(rec.ManaMax))
	add("manaspent", sqlUint64(rec.ManaSpent))
	add("soul", int64(rec.Soul))
	add("town_id", int64(rec.TownID))
	add("posx", int64(rec.LoginPos.X))
	add("posy", int64(rec.LoginPos.Y))
	add("posz", int64(rec.LoginPos.Z))
	// C++ ostream emits capacity at six significant digits. Bind the text so each
	// engine converts it like the original literal. Load uses getDataInt.
	capText, ok := cppDouble(rec.Cap)
	if !ok {
		return errors.New("invalid player capacity")
	}
	add("cap", capText)
	add("sex", int64(rec.Sex))
	add("balance", sqlUint64(rec.Balance))
	add("stamina", sqlUint64(rec.Stamina))

	skull := rec.Skull
	// Preserve the configured black skull in place of the original unconditional red skull.
	if skull == enums.SKULL_BLACK && !cfg.current().UseBlackSkull {
		skull = enums.SKULL_RED
	}
	add("skull", int64(skull))
	add("skulltime", rec.SkullTime)
	add("promotion", int64(rec.Promotion))
	if cfg.current().StoreDirection {
		add("direction", int64(rec.Direction))
	}
	if !rec.Virtual && !rec.AccountManager && rec.SaveDescription {
		add("description", rec.Description)
	}
	add("conditions", blob(rec.Conditions))
	add("loss_experience", int64(rec.LossExperience))
	add("loss_mana", int64(rec.LossMana))
	add("loss_skills", int64(rec.LossSkills))
	add("loss_containers", int64(rec.LossContainers))
	add("loss_items", int64(rec.LossItems))
	add("lastlogout", rec.LastLogout)
	if cfg.current().Blessings && (rec.Premium || !cfg.current().BlessingOnlyPremium) {
		add("blessings", int64(rec.Blessings))
	}
	add("marriage", int64(rec.Marriage))
	if cfg.current().IngameGuildManagement {
		rank, err := rankIDByLevel(tx, rec.GuildID, rec.GuildLevel)
		if err != nil {
			return err
		}
		add("guildnick", rec.GuildNick)
		add("rank_id", int64(rank))
	}
	add("vocation", int64(rec.Vocation))
	set.WriteString(playerUpdateWhere)
	set.WriteString(tx.UpdateLimiter())
	_, err := tx.Exec(set.String(), append(args, guid)...)
	return err
}

func savePlayerSkills(tx db.Tx, rec *PlayerRecord, guid int64) error {
	for k := enums.SKILL_FIRST; k <= enums.SKILL_LAST; k++ {
		sk := rec.Skills[k]
		if _, err := tx.Exec("UPDATE `player_skills` SET `value` = ?, `count` = ? WHERE `player_id` = ? AND `skillid` = ?"+tx.UpdateLimiter(),
			int64(sk.Level), sqlUint64(sk.Tries), guid, int64(k)); err != nil {
			return err
		}
	}
	return nil
}

func savePlayerSpells(tx db.Tx, guid int64, spells []string) error {
	if _, err := tx.Exec("DELETE FROM `player_spells` WHERE `player_id` = ?", guid); err != nil {
		return err
	}
	ins := newInserter(tx, "INSERT INTO `player_spells` (`player_id`, `name`) VALUES ")
	for _, sp := range spells {
		if err := ins.addRow(guid, sp); err != nil {
			return err
		}
	}
	return ins.flushRows()
}

func savePlayerItems(tx db.Tx, rec *PlayerRecord, guid int64) error {
	if _, err := tx.Exec("DELETE FROM `player_items` WHERE `player_id` = ?", guid); err != nil {
		return err
	}
	if err := saveItems(tx, "INSERT INTO `player_items` (`player_id`, `pid`, `sid`, `itemtype`, `count`, `attributes`) VALUES ", guid, rec.Inventory); err != nil {
		return err
	}

	if _, err := tx.Exec("DELETE FROM `player_depotitems` WHERE `player_id` = ?", guid); err != nil {
		return err
	}
	return saveItems(tx, "INSERT INTO `player_depotitems` (`player_id`, `pid`, `sid`, `itemtype`, `count`, `attributes`) VALUES ", guid, rec.Depots)
}

func savePlayerGuildInvites(tx db.Tx, guid int64, invites []uint32) error {
	if _, err := tx.Exec("DELETE FROM `guild_invites` WHERE player_id = ?", guid); err != nil {
		return err
	}
	ins := newInserter(tx, "INSERT INTO `guild_invites` (`player_id`, `guild_id`) VALUES ")
	for _, g := range invites {
		if err := ins.addRow(guid, int64(g)); err != nil {
			return err
		}
	}
	return ins.flushRows()
}

func savePlayerVIP(tx db.Tx, rec *PlayerRecord, guid int64, cfg Config) error {
	var delSQL, insSQL string
	var delArg int64
	vipPerPlayer := cfg.current().VIPListPerPlayer
	if !vipPerPlayer {
		delSQL = "DELETE FROM `account_viplist` WHERE `account_id` = ? AND `world_id` = ?"
		insSQL = "INSERT INTO `account_viplist` (`account_id`, `world_id`, `player_id`) VALUES "
		delArg = int64(rec.AccountID)
		if _, err := tx.Exec(delSQL, delArg, int64(cfg.WorldID)); err != nil {
			return err
		}
	} else {
		delSQL = "DELETE FROM `player_viplist` WHERE `player_id` = ?"
		insSQL = "INSERT INTO `player_viplist` (`player_id`, `vip_id`) VALUES "
		if _, err := tx.Exec(delSQL, guid); err != nil {
			return err
		}
	}
	vips := slices.Clone(rec.VIP)
	slices.Sort(vips)
	vips = slices.Compact(vips)
	ins := newInserter(tx, insSQL)
	for batch := range slices.Chunk(vips, 500) {
		args := make([]any, 1, len(batch)+1)
		args[0] = cfg.WorldID
		for _, v := range batch {
			args = append(args, v)
		}
		q := "SELECT `id` FROM `players` WHERE `world_id` = ? AND `deleted` = 0 AND `id` IN (?" + strings.Repeat(", ?", len(batch)-1) + ") ORDER BY `id`"
		r, err := tx.StoreQuery(q, args...)
		if err != nil {
			return err
		}
		if r == nil {
			continue
		}
		for {
			v := int64(uint32(r.Int("id")))
			if vipPerPlayer {
				if err := ins.addRow(guid, v); err != nil {
					r.Close()
					return err
				}
			} else if err := ins.addRow(delArg, int64(cfg.WorldID), v); err != nil {
				r.Close()
				return err
			}
			if !r.Next() {
				break
			}
		}
		r.Close()
	}
	return ins.flushRows()
}

func rankIDByLevel(d db.DB, guild uint32, level enums.GuildLevel) (uint32, error) {
	r, err := d.StoreQuery("SELECT `id` FROM `guild_ranks` WHERE `guild_id` = " + u(guild) + " AND `level` = " + strconv.Itoa(int(level)) + " LIMIT 1")
	if err != nil || r == nil {
		return 0, err
	}
	defer r.Close()
	return uint32(r.Int("id")), nil
}

// firstItemSID is the first SID the legacy item serializer assigns to a root.
const firstItemSID = 101

// saveItems assigns roots sid 101 onward, then numbers their descendants breadth-first.
func saveItems(d db.DB, prefix string, guid int64, roots []ItemRecord) error {
	return saveItemsFrom(d, prefix, guid, roots, firstItemSID)
}

func saveItemsFrom(d db.DB, prefix string, guid int64, roots []ItemRecord, running int64) error {
	type stack struct {
		c   *ItemRecord
		sid int64
	}
	ins := newInserter(d, prefix)
	var queue []stack
	for k := range roots {
		it := &roots[k]
		if err := ins.addRow(guid, int64(it.Slot), running, int64(it.ID), int64(it.Count), blob(it.Attrs)); err != nil {
			return err
		}
		if len(it.Items) > 0 {
			queue = append(queue, stack{it, running})
		}
		running++
	}
	for len(queue) > 0 {
		st := queue[0]
		queue = queue[1:]
		for k := range st.c.Items {
			it := &st.c.Items[k]
			if err := ins.addRow(guid, st.sid, running, int64(it.ID), int64(it.Count), blob(it.Attrs)); err != nil {
				return err
			}
			if len(it.Items) > 0 {
				queue = append(queue, stack{it, running})
			}
			running++
		}
	}
	return ins.flushRows()
}
