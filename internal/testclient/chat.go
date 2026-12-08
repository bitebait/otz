// SPDX-License-Identifier: GPL-3.0-or-later

package testclient

import "github.com/bitebait/otz/internal/enums"

func putU32(b []byte, v uint32) []byte {
	return append(b, byte(v), byte(v>>8), byte(v>>16), byte(v>>24))
}

func putStr(b []byte, s string) []byte { return append(putU16(b, uint16(len(s))), s...) }

func channelPacket(op byte, id uint16) []byte { return putU16([]byte{op}, id) }

func namePacket(op byte, name string) []byte { return putStr([]byte{op}, name) }

// Private and rule violation replies carry a name. Channel speech carries a u16 channel ID.
func sayPacket(class enums.SpeakClasses, receiver string, channel uint16, text string) []byte {
	b := []byte{0x96, byte(class)}
	switch class {
	case enums.SPEAK_PRIVATE, enums.SPEAK_PRIVATE_RED, enums.SPEAK_RVR_ANSWER:
		b = putStr(b, receiver)
	case enums.SPEAK_CHANNEL_Y, enums.SPEAK_CHANNEL_RN, enums.SPEAK_CHANNEL_RA:
		b = putU16(b, channel)
	}
	return putStr(b, text)
}

func writePacket(windowTextID uint32, text string) []byte {
	return putStr(putU32([]byte{0x89}, windowTextID), text)
}

func housePacket(list uint8, windowTextID uint32, text string) []byte {
	return putStr(putU32([]byte{0x8A, list}, windowTextID), text)
}

func extendedPacket(op uint8, buffer string) []byte { return putStr([]byte{0x32, op}, buffer) }

// RequestChannels sends the 0x97 channel-list request.
func (g *Game) RequestChannels() error { return g.Raw(0x97) }

// OpenChannel sends the 0x98 request to open one channel.
func (g *Game) OpenChannel(id uint16) error { return g.Raw(channelPacket(0x98, id)...) }

// CloseChannel sends the 0x99 request to leave one channel.
func (g *Game) CloseChannel(id uint16) error { return g.Raw(channelPacket(0x99, id)...) }

// OpenPrivate sends the 0x9A request to open a private conversation.
func (g *Game) OpenPrivate(name string) error { return g.Raw(namePacket(0x9A, name)...) }

// ProcessReport sends the 0x9B request to open a rule-violation report.
func (g *Game) ProcessReport(reporter string) error { return g.Raw(namePacket(0x9B, reporter)...) }

// CloseReport sends the 0x9C request to close a rule-violation report.
func (g *Game) CloseReport(reporter string) error { return g.Raw(namePacket(0x9C, reporter)...) }

// CancelReport sends the 0x9D request to cancel the current report.
func (g *Game) CancelReport() error { return g.Raw(0x9D) }

// CreatePrivateChannel sends the 0xAA request to open a private channel.
func (g *Game) CreatePrivateChannel() error { return g.Raw(0xAA) }

// Invite sends the 0xAB request to invite a player into the private channel.
func (g *Game) Invite(name string) error { return g.Raw(namePacket(0xAB, name)...) }

// Exclude sends the 0xAC request to remove a player from the private channel.
func (g *Game) Exclude(name string) error { return g.Raw(namePacket(0xAC, name)...) }

// Rule violation reports (class 9) carry no extra field.
func (g *Game) SayAs(class enums.SpeakClasses, receiver string, channel uint16, text string) error {
	return g.Raw(sayPacket(class, receiver, channel, text)...)
}

// WriteText sends the 0x89 text-window reply.
func (g *Game) WriteText(windowTextID uint32, text string) error {
	return g.Raw(writePacket(windowTextID, text)...)
}

// HouseList sends the 0x8A house-list edit.
func (g *Game) HouseList(list uint8, windowTextID uint32, text string) error {
	return g.Raw(housePacket(list, windowTextID, text)...)
}

// ReportBug sends the 0xE6 bug-report comment.
func (g *Game) ReportBug(comment string) error { return g.Raw(putStr([]byte{0xE6}, comment)...) }

// ExtendedOpcode sends the 0x32 extended-opcode payload.
func (g *Game) ExtendedOpcode(op uint8, buffer string) error {
	return g.Raw(extendedPacket(op, buffer)...)
}
