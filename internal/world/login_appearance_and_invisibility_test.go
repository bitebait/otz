// SPDX-License-Identifier: GPL-3.0-or-later

package world

type loginRecordScripts struct {
	*recScripts
	onRecord func(*Player)
}

func (s loginRecordScripts) OnRecord(current, old uint32, p *Player) {
	s.recScripts.OnRecord(current, old, p)
	s.onRecord(p)
}
