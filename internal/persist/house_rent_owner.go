// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/bitebait/otz/internal/db"
)

// HouseRentOwnerKey distinguishes a character ID from a guild ID when finding who pays rent.
type HouseRentOwnerKey struct {
	ID    uint32
	Guild bool
}

// HouseRentOwner is the persisted image. World resolves flags from GroupID.
type HouseRentOwner struct {
	Key          HouseRentOwnerKey
	GuildFound   bool
	GUID         uint32
	PlayerFound  bool
	Name         string
	AccountID    uint32
	AccountFound bool
	GroupID      int32
	PremiumDays  int32
	LastLogin    int64
	Save         bool
	Balance      uint64
}

const rentOwnerBatchSize = 128

// LoadHouseRentOwners resolves character and guild owners in a consistent view of the specified world.
func (w *worldSaveWriter) LoadHouseRentOwners(ctx context.Context, worldID int32, keys []HouseRentOwnerKey) (map[HouseRentOwnerKey]HouseRentOwner, error) {
	if len(keys) == 0 {
		return nil, nil
	}
	tx, err := db.BeginReadSnapshotContext(ctx, w.db.NewScope())
	if err != nil {
		return nil, fmt.Errorf("begin rent owner snapshot: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	owners, err := readHouseRentOwners(tx, worldID, keys, false)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("close rent owner snapshot: %w", err)
	}
	return owners, nil
}

func readHouseRentOwners(d db.DB, worldID int32, keys []HouseRentOwnerKey, lock bool) (map[HouseRentOwnerKey]HouseRentOwner, error) {
	var players, guilds []any
	out := make(map[HouseRentOwnerKey]HouseRentOwner, len(keys))
	for _, key := range keys {
		if _, ok := out[key]; ok {
			continue
		}
		out[key] = HouseRentOwner{Key: key}
		if key.Guild {
			guilds = append(guilds, key.ID)
		} else {
			players = append(players, key.ID)
		}
	}
	const fields = "p.`id` AS `guid`, p.`id` IS NOT NULL AS `player_found`, p.`name`, p.`account_id`, p.`group_id`, p.`lastlogin`, p.`save`, p.`balance`, a.`id` AS `account_row`, a.`premdays`"
	const accountJoin = " LEFT JOIN `accounts` a ON a.`id` = p.`account_id`"
	const byPlayer = "SELECT p.`id` AS `lookup_id`, " + fields + " FROM `players` p" + accountJoin +
		" WHERE p.`world_id` = ? AND p.`deleted` = 0 AND p.`id` IN ("
	const byGuild = "SELECT g.`id` AS `lookup_id`, g.`ownerid`, " + fields +
		" FROM `guilds` g LEFT JOIN `players` p ON p.`id` = g.`ownerid` AND p.`world_id` = g.`world_id` AND p.`deleted` = 0" +
		accountJoin + " WHERE g.`world_id` = ? AND g.`id` IN ("
	if err := queryRentOwners(d, worldID, players, byPlayer, false, lock, out); err != nil {
		return nil, fmt.Errorf("read world %d rent players: %w", worldID, err)
	}
	if err := queryRentOwners(d, worldID, guilds, byGuild, true, lock, out); err != nil {
		return nil, fmt.Errorf("read world %d rent guild leaders: %w", worldID, err)
	}
	return out, nil
}

func queryRentOwners(d db.DB, worldID int32, ids []any, base string, guild, lock bool, out map[HouseRentOwnerKey]HouseRentOwner) error {
	for chunk := range slices.Chunk(ids, rentOwnerBatchSize) {
		query := base + placeholders(len(chunk)) + ")" + rentReadLock(d, lock)
		r, err := d.StoreQuery(query, append([]any{worldID}, chunk...)...)
		if err != nil {
			return err
		}
		if r != nil {
			forEach(r, func(r db.Result) {
				key := HouseRentOwnerKey{ID: uint32(r.Int("lookup_id")), Guild: guild}
				guid := uint32(r.Int("guid"))
				owner := HouseRentOwner{
					Key: key, GuildFound: guild, GUID: guid, PlayerFound: r.Int("player_found") != 0,
					Name: r.String("name"), AccountID: uint32(r.Int("account_id")), AccountFound: r.Int("account_row") > 0,
					GroupID: int32(r.Int("group_id")), PremiumDays: int32(r.Int("premdays")),
					LastLogin: r.Int("lastlogin"), Save: int32(r.Int("save")) != 0, Balance: spendableBalance(r.Int("balance")),
				}
				if guild {
					owner.GUID = uint32(r.Int("ownerid"))
				}
				out[key] = owner
			})
		}
	}
	return nil
}

// A negative signed column holds no spendable funds; wrapping it to an unsigned
// value would let a bank debit pass the sufficiency guard.
func spendableBalance(stored int64) uint64 {
	return uint64(max(stored, 0))
}

func rentReadLock(d db.DB, lock bool) string {
	if lock && d.Engine() == db.EngineMySQL {
		return " FOR UPDATE"
	}
	return ""
}

func placeholders(n int) string {
	return "?" + strings.Repeat(",?", n-1)
}
