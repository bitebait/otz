// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/tools"
)

// PlayerNameIdentity carries the canonical name, GUID and VIP group of a character.
type PlayerNameIdentity struct {
	tools.NameHit
	GroupID uint32
}

// PlayerNameResolver resolves online and offline characters in the directory.
type PlayerNameResolver interface {
	ResolvePlayerName(name string, source tools.NameSource, multiworld bool) (PlayerNameIdentity, tools.NameStatus, error)
}

// PlayerNameBatchResolver resolves multiple selectors in the character directory.
type PlayerNameBatchResolver interface {
	ResolvePlayerNames(names []string, source tools.NameSource, multiworld bool) (map[string]PlayerNameMatch, error)
}

// PlayerNameMatch records the identity and outcome of one selector in a batch.
type PlayerNameMatch struct {
	tools.NameHit
	Status tools.NameStatus
}

// ResolvePlayerName uses a fresh lookup so a cached spelling cannot hide another candidate.
func (s *store) ResolvePlayerName(name string, source tools.NameSource, multiworld bool) (PlayerNameIdentity, tools.NameStatus, error) {
	row, status, err := s.resolvePlayerName(s.db, name, source, AnyAccount, multiworld)
	return PlayerNameIdentity{
		NameHit: tools.NameHit{GUID: row.GUID, Canonical: row.Name}, GroupID: row.groupID,
	}, status, err
}

type playerNameRow struct {
	tools.NameCandidate
	accountID, groupID uint32
}

func (s *store) resolvePlayerName(d db.DB, name string, source tools.NameSource, accountID uint32, multiworld bool) (playerNameRow, tools.NameStatus, error) {
	if _, status, err := tools.ResolveName(source, name, nil); err != nil || name == "" {
		return playerNameRow{}, status, err
	}
	rows, err := s.readPlayerNameRows(d, []string{name}, source, accountID, multiworld)
	if err != nil {
		return playerNameRow{}, tools.NameReadError, err
	}
	candidates := make([]tools.NameCandidate, 0, len(rows))
	for _, row := range rows {
		candidates = append(candidates, row.NameCandidate)
	}
	hit, status, err := tools.ResolveName(source, name, candidates)
	if status == tools.NameFound {
		for _, row := range rows {
			if row.GUID == hit.GUID {
				return row, status, err
			}
		}
	}
	return playerNameRow{}, status, err
}

// ResolvePlayerNames reads fresh candidates in bounded batches.
func (s *store) ResolvePlayerNames(names []string, source tools.NameSource, multiworld bool) (map[string]PlayerNameMatch, error) {
	matches := make(map[string]PlayerNameMatch, len(names))
	var pending []string
	for _, name := range names {
		if _, seen := matches[name]; seen {
			continue
		}
		if _, _, err := tools.ResolveName(source, name, nil); err != nil {
			return nil, err
		}
		matches[name] = PlayerNameMatch{Status: tools.NameAbsent}
		if name != "" {
			pending = append(pending, name)
		}
	}
	// Bound both the SQLite expression depth and the MySQL index ranges.
	const batchSize = 100
	for chunk := range slices.Chunk(pending, batchSize) {
		rows, err := s.readPlayerNameRows(s.db, chunk, source, AnyAccount, multiworld)
		if err != nil {
			return nil, err
		}
		bySpelling := make(map[string][]tools.NameCandidate)
		for _, row := range rows {
			key := tools.ToLower(row.Name)
			bySpelling[key] = append(bySpelling[key], row.NameCandidate)
		}
		for _, name := range chunk {
			candidates := bySpelling[tools.ToLower(name)]
			if alt, ok := alternativeStoredPlayerName(name, source); ok {
				candidates = slices.Concat(candidates, bySpelling[tools.ToLower(alt)])
			}
			hit, status, err := tools.ResolveName(source, name, candidates)
			if err != nil {
				return nil, err
			}
			matches[name] = PlayerNameMatch{NameHit: hit, Status: status}
		}
	}
	return matches, nil
}

func (s *store) readPlayerNameRows(d db.DB, names []string, source tools.NameSource, accountID uint32, multiworld bool) ([]playerNameRow, error) {
	query := "SELECT `id`, `name`, `account_id`, `group_id` FROM `players` WHERE `deleted` = 0"
	var args []any
	if !multiworld {
		query += " AND `world_id` = ?"
		args = append(args, s.cfg.WorldID)
	}
	if accountID != AnyAccount {
		query += " AND `account_id` = ?"
		args = append(args, accountID)
	}
	query, args = appendNameBounds(d.Engine(), query, args, names, source)
	r, err := d.StoreQuery(query, args...)
	if err != nil {
		return nil, fmt.Errorf("read character name candidates: %w", err)
	}
	var rows []playerNameRow
	if r != nil {
		forEach(r, func(r db.Result) {
			guid := uint32(int32(r.Int("id")))
			candidate := tools.NameCandidate{GUID: guid, Name: string(r.Blob("name"))}
			rows = append(rows, playerNameRow{candidate, uint32(int32(r.Int("account_id"))), uint32(int32(r.Int("group_id")))})
		})
	}
	return rows, nil
}

var namePrefixEscaper = strings.NewReplacer("!", "!!", "%", "!%", "_", "!_")

func alternativeStoredPlayerName(name string, source tools.NameSource) (string, bool) {
	alternative := tools.ProjectClientName
	if source == tools.NameSourceLatin1 || !utf8.ValidString(name) {
		alternative = tools.ExpandClientName
	}
	alt, ok := alternative(name)
	return alt, ok && alt != name
}

func appendNameBounds(engine db.Engine, query string, args []any, names []string, source tools.NameSource) (string, []any) {
	var spellings []string
	for _, name := range names {
		spellings = append(spellings, name)
		if alt, ok := alternativeStoredPlayerName(name, source); ok {
			spellings = append(spellings, alt)
		}
	}
	// The name index bounds the candidate read. The codec decides equality on the returned bytes.
	var conditions []string
	seen := make(map[string]bool)
	for _, spelling := range spellings {
		for _, prefix := range namePrefixes(spelling) {
			if seen[prefix] {
				continue
			}
			seen[prefix] = true
			if engine == db.EngineSQLite {
				if end := namePrefixEnd(prefix); end != "" {
					conditions = append(conditions, "(`name` >= ? AND `name` < ?)")
					args = append(args, prefix, end)
				} else {
					conditions = append(conditions, "`name` >= ?")
					args = append(args, prefix)
				}
				continue
			}
			pattern := namePrefixEscaper.Replace(prefix) + "%"
			if utf8.ValidString(pattern) {
				conditions = append(conditions, "`name` LIKE ? ESCAPE '!'")
				args = append(args, pattern)
			} else {
				conditions = append(conditions, "`name` LIKE (CASE WHEN @@character_set_connection = 'latin1' THEN CAST(UNHEX(?) AS CHAR) END) ESCAPE '!'")
				args = append(args, hex.EncodeToString([]byte(pattern)))
			}
		}
	}
	query += " AND (" + strings.Join(conditions, " OR ") + ")"
	if engine == db.EngineSQLite {
		query += " AND `name` COLLATE NOCASE IN (" + strings.TrimSuffix(strings.Repeat("?,", len(spellings)), ",") + ")"
		for _, spelling := range spellings {
			args = append(args, spelling)
		}
	}
	return query, args
}

func namePrefixes(name string) []string {
	prefixes := []string{""}
	for range 2 {
		if name == "" {
			break
		}
		r, size := utf8.DecodeRuneInString(name)
		unit := name[:size]
		name = name[size:]
		for i, prefix := range prefixes {
			prefixes[i] = prefix + unit
			switch {
			case r >= 'A' && r <= 'Z':
				prefixes = append(prefixes, prefix+string(r+('a'-'A')))
			case r >= 'a' && r <= 'z':
				prefixes = append(prefixes, prefix+string(r-('a'-'A')))
			}
		}
	}
	return prefixes
}

func namePrefixEnd(prefix string) string {
	end := []byte(prefix)
	for i := len(end) - 1; i >= 0; i-- {
		if end[i] != 0xff {
			end[i]++
			return string(end[:i+1])
		}
	}
	return ""
}
