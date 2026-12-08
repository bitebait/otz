// SPDX-License-Identifier: GPL-3.0-or-later

package testclient

import (
	"net"
	"slices"
	"testing"
	"time"
)

func TestAttackSendsOnlyTargetID(t *testing.T) {
	sender, receiver := net.Pipe()
	defer sender.Close()
	defer receiver.Close()
	client := &Game{w: &wire{nc: sender, timeout: time.Second}}
	remote := &wire{nc: receiver, timeout: time.Second, sum: true, xtea: true}
	sent := make(chan error, 1)
	go func() { sent <- client.Attack(0xFEDCBA98) }()
	got, err := remote.readFrame()
	if err != nil {
		t.Fatal(err)
	}
	if err := <-sent; err != nil {
		t.Fatal(err)
	}
	if want := []byte{0xA1, 0x98, 0xBA, 0xDC, 0xFE}; !slices.Equal(got, want) {
		t.Fatalf("attack = % x, expected % x", got, want)
	}
}
