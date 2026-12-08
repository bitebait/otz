// SPDX-License-Identifier: GPL-3.0-or-later

package testclient

import (
	"fmt"
	"time"

	"github.com/bitebait/otz/internal/netmsg"
)

// Status request flags. The values are the protocol bits.
const (
	ReqBasicServerInfo    uint16 = 0x01
	ReqServerOwnerInfo    uint16 = 0x02
	ReqMiscServerInfo     uint16 = 0x04
	ReqPlayersInfo        uint16 = 0x08
	ReqServerMapInfo      uint16 = 0x10
	ReqExtPlayersInfo     uint16 = 0x20
	ReqPlayerStatusInfo   uint16 = 0x40
	ReqServerSoftwareInfo uint16 = 0x80
)

// StatusPlayer is one name and level from the status list.
type StatusPlayer struct {
	Name  string
	Level uint32
}

// Only requested blocks are populated. Got identifies the received blocks.
type StatusInfo struct {
	Got uint16

	ServerName, IP, Port            string         // 0x10
	OwnerName, OwnerEmail           string         // 0x11
	Motd, Location, URL             string         // 0x12
	Uptime                          uint64         // 0x12, high u32 then low u32.
	PlayersOnline, PlayersMax, Peak uint32         // 0x20
	MapName, MapAuthor              string         // 0x30
	MapWidth, MapHeight             uint16         // 0x30
	Players                         []StatusPlayer // 0x21
	PlayerOnline                    bool           // 0x22
	SoftwareName, SoftwareVersion   string         // 0x23
	SoftwareProtocol                string         // 0x23
}

// StatusXML reads the plain info document from the status port.
func StatusXML(addr string, withPlayers bool, timeout time.Duration) (string, error) {
	w, err := dial(addr, timeout)
	if err != nil {
		return "", err
	}
	defer w.Close()
	pkt := []byte{0xFF, 0xFF, 'i', 'n', 'f', 'o'}
	if withPlayers {
		pkt = append(pkt, 0x01)
	}
	if err := w.writePlain(pkt); err != nil {
		return "", err
	}
	b, err := w.readAll()
	return string(b), err
}

// player supplies the name for block 0x22.
func StatusQuery(addr string, bits uint16, player string, timeout time.Duration) (*StatusInfo, error) {
	w, err := dial(addr, timeout)
	if err != nil {
		return nil, err
	}
	defer w.Close()
	w.sum = false
	pkt := []byte{0xFF, 0x01, byte(bits), byte(bits >> 8)}
	if bits&ReqPlayerStatusInfo != 0 {
		pkt = append(pkt, byte(len(player)), byte(len(player)>>8))
		pkt = append(pkt, player...)
	}
	if err := w.writePlain(pkt); err != nil {
		return nil, err
	}
	payload, err := w.readFrame()
	if err != nil {
		return nil, err
	}
	return parseStatusInfo(payload, bits)
}

func parseStatusInfo(b []byte, bits uint16) (*StatusInfo, error) {
	m := netmsg.NewNetworkMessage()
	copy(m.BodyBuffer(), b)
	m.SetReceived(len(b))
	si := &StatusInfo{}
	for _, want := range []struct {
		bit uint16
		op  byte
	}{{ReqBasicServerInfo, 0x10}, {ReqServerOwnerInfo, 0x11}, {ReqMiscServerInfo, 0x12}, {ReqPlayersInfo, 0x20},
		{ReqServerMapInfo, 0x30}, {ReqExtPlayersInfo, 0x21}, {ReqPlayerStatusInfo, 0x22}, {ReqServerSoftwareInfo, 0x23}} {
		if bits&want.bit == 0 {
			continue
		}
		if op := m.GetU8(); op != want.op {
			return nil, fmt.Errorf("testclient: block 0x%02X where 0x%02X was expected", op, want.op)
		}
		si.Got |= want.bit
		switch want.op {
		case 0x10:
			si.ServerName, si.IP, si.Port = m.GetString(), m.GetString(), m.GetString()
		case 0x11:
			si.OwnerName, si.OwnerEmail = m.GetString(), m.GetString()
		case 0x12:
			si.Motd, si.Location, si.URL = m.GetString(), m.GetString(), m.GetString()
			hi, lo := m.GetU32(), m.GetU32()
			si.Uptime = uint64(hi)<<32 | uint64(lo)
		case 0x20:
			si.PlayersOnline, si.PlayersMax, si.Peak = m.GetU32(), m.GetU32(), m.GetU32()
		case 0x30:
			si.MapName, si.MapAuthor = m.GetString(), m.GetString()
			si.MapWidth, si.MapHeight = m.GetU16(), m.GetU16()
		case 0x21:
			n := int(m.GetU32())
			for i := 0; i < n && !m.Overrun(); i++ {
				si.Players = append(si.Players, StatusPlayer{Name: m.GetString(), Level: m.GetU32()})
			}
		case 0x22:
			si.PlayerOnline = m.GetU8() == 1
		case 0x23:
			si.SoftwareName, si.SoftwareVersion, si.SoftwareProtocol = m.GetString(), m.GetString(), m.GetString()
		}
	}
	return si, check(m)
}
