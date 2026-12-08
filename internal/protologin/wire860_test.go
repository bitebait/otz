// SPDX-License-Identifier: GPL-3.0-or-later

package protologin

import (
	"encoding/hex"
	"testing"
)

func TestWire860LoginFrames(t *testing.T) {
	st := newStore(sha1Acc(2, "acc", "secret", "Alice"))
	e := newEnv(t, st, []IPMask{{loopbackIP, 0xFFFFFFFF}})
	e.board.SetMotdID(0)

	// Independent vectors use OS 2, nonzero DAT/SPR/PIC signatures and the r3777 RSA key.
	const request = "9500874895790102005c034433221188776655ccbbaa99" +
		"6eb1ae2fcfbdff7586cf13a95e0fbc3d4d4e6b16cefbe47a0af89139eef4a4118" +
		"25744b18b033cc779bfac91a62c6bf4e1b0e194974993b45848b3352d06295e273f" +
		"ebf85c881a4ee93cafbad45334c4816b2eccfe5816a89c2c17647486e54d8f433be" +
		"8cbe1ea293b7d5ad5ffb56c1c0961dc0679bf9afedef7cfd597da09d8"
	const reply = "2c00f2139ea9be468e6aa81f61895be7e5e784d1c564eeb96c08277f0e01c16c1754e89935d707c1d398c7642b3a"
	pkt, err := hex.DecodeString(request)
	if err != nil {
		t.Fatal(err)
	}
	if got := hex.EncodeToString(dialSend(t, e, pkt)); got != reply {
		t.Fatalf("login reply = %s, want %s", got, reply)
	}
}
