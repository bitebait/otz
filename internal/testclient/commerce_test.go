// SPDX-License-Identifier: GPL-3.0-or-later

package testclient

import (
	"reflect"
	"testing"

	"github.com/bitebait/otz/internal/position"
)

func TestParseCommerce(t *testing.T) {
	info := func(id uint16) ItemKind { return ItemKind{HasCount: id == 0x1234} }
	cases := []struct {
		packet []byte
		want   Event
	}{
		{[]byte{0x7A, 1, 0x34, 0x12, 5, 2, 0, 'A', 0xE9, 0xD2, 0x04, 0, 0, 0x68, 1, 0, 0, 0xFF, 0xFF, 0xFF, 0xFF},
			Event{Op: 0x7A, ShopOffers: []ShopOffer{{ClientID: 0x1234, SubType: 5, Name: "A\xe9", Weight: 1234, BuyPrice: 360, SellPrice: -1}}}},
		{[]byte{0x7B, 0x78, 0x56, 0x34, 0xF2, 2, 0x34, 0x12, 0xFF, 0x78, 0x56, 0},
			Event{Op: 0x7B, Value: 0xF2345678, ShopGoods: []ShopGood{{ClientID: 0x1234, Count: 255}, {ClientID: 0x5678}}}},
		{[]byte{0x7C}, Event{Op: 0x7C}},
		{[]byte{0x7D, 3, 0, 'B', 'o', 'b', 1, 0x78, 0x56}, Event{Op: 0x7D, Name: "Bob", TradeItems: []Item{{ClientID: 0x5678}}}},
		{[]byte{0x7E, 3, 0, 'A', 'n', 'a', 2, 0x78, 0x56, 0x34, 0x12, 3}, Event{Op: 0x7E, Name: "Ana",
			TradeItems: []Item{{ClientID: 0x5678}, {ClientID: 0x1234, HasCount: true, Count: 3}}}},
		{[]byte{0x7F}, Event{Op: 0x7F}},
		{[]byte{0xAA, 0, 0, 0, 0, 3, 0, 'N', 'P', 'C', 0, 0, 5, 0x34, 0x12, 0x78, 0x56, 7, 4, 0, '{', 'o', 'i', '}'},
			Event{Op: 0xAA, Name: "NPC", Class: 5, Pos: position.Position{X: 0x1234, Y: 0x5678, Z: 7}, Text: "{oi}"}},
	}
	var frame []byte
	var want []Event
	for _, tc := range cases {
		frame = append(frame, tc.packet...)
		want = append(want, tc.want)
		for cut := 1; cut < len(tc.packet); cut++ {
			if have, err := parsePayload(tc.packet[:cut], newView(), info); err == nil || (tc.packet[0] != 0xAA && len(have) != 0) {
				t.Errorf("0x%02X at cut %d: events %+v, error %v", tc.packet[0], cut, have, err)
			}
		}
	}
	if got, err := parsePayload(frame, newView(), info); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("frame: %+v, error %v; expected %+v", got, err, want)
	}
}
