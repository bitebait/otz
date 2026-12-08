// SPDX-License-Identifier: GPL-3.0-or-later

package protogame

import (
	"github.com/bitebait/otz/internal/netmsg"
)

func readL6GamePayload(h *hero) *netmsg.NetworkMessage {
	p := h.c.readPayload()
	m := netmsg.NewNetworkMessage()
	copy(m.BodyBuffer(), p)
	m.SetReceived(len(p))
	return m
}
