// SPDX-License-Identifier: GPL-3.0-or-later

package world

import "github.com/bitebait/otz/internal/persist"

// transferToDepotForTest stages only the depot movement, without waking sleepers or kicking players.
func transferToDepotForTest(h *House) bool {
	if h.townID == 0 {
		return false
	}
	outcome, err := h.g.durable(func(st *stage) (persist.TransferBatch, error) {
		if err := h.stageTransferToDepot(st); err != nil {
			return persist.TransferBatch{}, err
		}
		st.house(h).items = true
		return st.build()
	})
	return h.g.durableOK(outcome, err, "test depot transfer", h.id)
}

func wakeUpBedsForTest(h *House) bool {
	outcome, err := h.g.durable(func(st *stage) (persist.TransferBatch, error) {
		if err := h.stageWakeUpBeds(st); err != nil {
			return persist.TransferBatch{}, err
		}
		st.house(h).items = true
		return st.build()
	})
	return h.g.durableOK(outcome, err, "test bed wake", h.id)
}
