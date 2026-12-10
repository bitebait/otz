// SPDX-License-Identifier: GPL-3.0-or-later

package protologin

import (
	"github.com/bitebait/otz/internal/netmsg"
	"github.com/bitebait/otz/internal/server"
	"github.com/bitebait/otz/internal/textlog"
	"github.com/bitebait/otz/internal/world"
)

// OldDeps is the status, key, and log used by pre-checksum clients.
type OldDeps struct {
	Status world.Status
	RSA    *netmsg.RSA
	Log    *textlog.Logger
}

// Register NewOldLoginService after the checksum login service.
func NewOldLoginService(d OldDeps) server.Service {
	return oldService(loginProtocolID, "old login protocol", d)
}

// NewOldGameService registers the pre-checksum game service.
func NewOldGameService(d OldDeps) server.Service {
	return oldService(oldGameID, "old game protocol", d)
}

func oldService(id uint8, name string, d OldDeps) server.Service {
	return server.Service{
		ID: id, SingleSocket: false, Checksum: false, Name: name,
		New: func(c *server.Conn) server.Protocol { return &oldProto{d: d} },
	}
}

type oldProto struct{ d OldDeps }

// OnConnect does nothing. The old client sends one frame.
func (p *oldProto) OnConnect(c *server.Conn) {}

// ParsePacket does nothing. The old client does not send further frames.
func (p *oldProto) ParsePacket(c *server.Conn, m *netmsg.NetworkMessage) {}

// OnClose does nothing. The old protocol keeps no connection state.
func (p *oldProto) OnClose(c *server.Conn) {}

// OnRecvFirstMessage answers a pre-checksum client from its first frame.
func (p *oldProto) OnRecvFirstMessage(c *server.Conn, msg *netmsg.NetworkMessage) {
	p.parseFirstPacket(c, msg)
}

// For version 760 and below, r3777 sends the refusal before trying the incompatible RSA block.
func (p *oldProto) parseFirstPacket(c *server.Conn, msg *netmsg.NetworkMessage) {
	if p.d.Status.State() == world.GAMESTATE_SHUTDOWN {
		c.Close()
		return
	}
	msg.Skip(2)
	version := msg.GetU16()
	msg.Skip(12)
	if version <= 760 {
		disconnectClient(c, 0x0A, ClientVersionString)
	}
	if err := msg.RSADecrypt(p.d.RSA); err != nil {
		c.Manager().ReportRSADecryptFailure(p.d.Log, c.IP(), err)
		c.CloseWith(server.CloseDecodeInvalid)
		return
	}
	var key [4]uint32
	for i := range key {
		key[i] = msg.GetU32()
	}
	c.EnableXTEA(key)
	if version <= 822 {
		c.DisableChecksum() // Old protocols never enable checksums.
	}
	disconnectClient(c, 0x0A, ClientVersionString)
}
