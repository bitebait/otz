// SPDX-License-Identifier: GPL-3.0-or-later

package world

import "github.com/bitebait/otz/internal/position"

// SendTutorial sends a tutorial hint to the connected client.
func (p *Player) SendTutorial(id uint8) {
	if p.client != nil {
		p.client.SendTutorial(id)
	}
}

// SendMapMarker sends a map marker to the connected client.
func (p *Player) SendMapMarker(pos position.Position, mark uint8, description string) {
	if p.client != nil {
		p.client.SendMapMarker(pos, mark, description)
	}
}

// SendExtendedOpcode sends a custom opcode and its payload to the connected client.
func (p *Player) SendExtendedOpcode(opcode uint8, buffer string) {
	if p.client != nil {
		p.client.SendExtendedOpcode(opcode, buffer)
	}
}
