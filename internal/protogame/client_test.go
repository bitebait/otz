// SPDX-License-Identifier: GPL-3.0-or-later

package protogame

import (
	"math"
	"testing"
	"time"
)

func TestClient_ChangeSpeedSaturates(t *testing.T) {
	h, p := hero4b(t, time.Unix(1_700_000_100, 0))
	h.onQueue(func() {
		h.client.SendChangeSpeed(&p.Creature, 220)
		h.client.SendChangeSpeed(&p.Creature, math.MaxUint16+1)
	})
	want := join([]byte{0x8F}, h.id, le16(220), []byte{0x8F}, h.id, le16(math.MaxUint16))
	eq(t, "speed 0x8F", h.c.readPayload(), want...)
}
