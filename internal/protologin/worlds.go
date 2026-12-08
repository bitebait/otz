// SPDX-License-Identifier: GPL-3.0-or-later

package protologin

import (
	"encoding/binary"
	"sort"

	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/textlog"
)

// WorldCharacter is one character row in a multi-world list.
type WorldCharacter = persist.WorldCharacter

// WorldCatalog supplies non-deleted characters across all worlds for a distributed login.
type WorldCatalog struct {
	Servers        *datapack.GameServers
	LoadCharacters func(accountID uint32) []persist.WorldCharacter
}

type catalogCharacter struct {
	name   string
	server datapack.GameServer
}

// Record the presence of a known world before filtering by client version.
func (catalog *WorldCatalog) characters(id uint32, version uint16, log *textlog.Logger) ([]catalogCharacter, bool) {
	if catalog.Servers == nil || catalog.LoadCharacters == nil {
		return nil, false
	}
	byName := make(map[string]datapack.GameServer)
	for _, ch := range catalog.LoadCharacters(id) {
		server, ok := catalog.Servers.Lookup(ch.WorldID)
		if !ok {
			log.Printf("[Warning - IOLoginData::loadAccount] Invalid server for player '%s'.\n", ch.Name)
			continue
		}
		byName[ch.Name] = server // When character names collide, the last valid row wins.
	}

	var list []catalogCharacter
	for name, server := range byName {
		if uint32(version) >= server.VersionMin && uint32(version) <= server.VersionMax {
			list = append(list, catalogCharacter{name: name, server: server})
		}
	}
	sort.Slice(list, func(i, j int) bool { return list[i].name < list[j].name })
	return list, len(byName) != 0
}

func (ch catalogCharacter) loginEntry() loginListEntry {
	// inet_addr produces network-order bytes. PutU32 writes little-endian.
	ip := binary.LittleEndian.Uint32(ch.server.IPv4[:])
	return loginListEntry{name: ch.name, label: ch.server.Name, ip: ip, port: uint16(ch.server.Port)}
}
