// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"github.com/bitebait/otz/internal/enums"
)

type rejectingGuildWriteStore struct {
	*guildFake
	rejectWrite, rejectOwner bool
}

func (s rejectingGuildWriteStore) SetGuildLevel(guid uint32, level enums.GuildLevel) bool {
	return !s.rejectWrite && s.guildFake.SetGuildLevel(guid, level)
}

func (s rejectingGuildWriteStore) SetGuildNick(guid uint32, nick string) bool {
	return !s.rejectWrite && s.guildFake.SetGuildNick(guid, nick)
}

func (s rejectingGuildWriteStore) SetMotd(guild uint32, message string) bool {
	return !s.rejectWrite && s.guildFake.SetMotd(guild, message)
}

func (s rejectingGuildWriteStore) UpdateOwnerID(guild, guid uint32) bool {
	return !s.rejectOwner && s.guildFake.UpdateOwnerID(guild, guid)
}
