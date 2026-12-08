// SPDX-License-Identifier: GPL-3.0-or-later

package netmsg

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"encoding/binary"
	"encoding/hex"
	"math/big"
	"os"
	"path/filepath"
	"testing"

	"github.com/bitebait/otz/internal/position"
)

// Independent vectors from Python struct, zlib and pow.

func unhex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

var testKey = [4]uint32{0x01020304, 0x05060708, 0x090A0B0C, 0x0D0E0F10}

func TestXTEAVector(t *testing.T) {
	buf := unhex(t, "0011223344556677")
	XTEAEncryptBlocks(buf, testKey)
	if got := hex.EncodeToString(buf); got != "11e0f04cf2ba2adc" {
		t.Fatalf("cipher = %s", got)
	}
	XTEADecryptBlocks(buf, testKey)
	if got := hex.EncodeToString(buf); got != "0011223344556677" {
		t.Fatalf("decipher = %s", got)
	}
}

// The public vector uses big-endian words. TFS uses little-endian words.
func TestXTEAPublicVector(t *testing.T) {
	var key [4]uint32
	for i := range key {
		key[i] = binary.BigEndian.Uint32([]byte{byte(4 * i), byte(4*i + 1), byte(4*i + 2), byte(4*i + 3)})
	}
	pt := unhex(t, "4142434445464748")
	buf := make([]byte, 8)
	binary.LittleEndian.PutUint32(buf[0:], binary.BigEndian.Uint32(pt[0:]))
	binary.LittleEndian.PutUint32(buf[4:], binary.BigEndian.Uint32(pt[4:]))
	XTEAEncryptBlocks(buf, key)
	out := make([]byte, 8)
	binary.BigEndian.PutUint32(out[0:], binary.LittleEndian.Uint32(buf[0:]))
	binary.BigEndian.PutUint32(out[4:], binary.LittleEndian.Uint32(buf[4:]))
	if got := hex.EncodeToString(out); got != "497df3d072612cb5" {
		t.Fatalf("public vector = %s", got)
	}
}

func TestAdler(t *testing.T) {
	d := make([]byte, 12000)
	for i := range d {
		d[i] = byte(i*31 + 7)
	}
	// Nonzero checksums come from zlib.adler32.
	for _, tc := range []struct {
		name string
		data []byte
		want uint32
	}{
		{"Wikipedia", []byte("Wikipedia"), 0x11E60398},
		{"empty", nil, 0},
		{"over limit", make([]byte, MaxSize+1), 0},
		{"12000 bytes", d, 0xb5bb59ea},
	} {
		if got := AdlerChecksum(tc.data); got != tc.want {
			t.Fatalf("%s: got %#x, want %#x", tc.name, got, tc.want)
		}
	}
}

const (
	rsaM = "0011223344556677889900aabbccddeeff01020304050607080910111213141516030a11181f262d343b424950575e656c737a81888f969da4abb2b9c0c7ced5dce3eaf1f8ff060d141b222930373e454c535a61686f767d848b9299a0a7aeb5bcc3cad1d8dfe6edf4fb020910171e252c333a41484f565d646b727980878e95"
	rsaC = "5d4c525aec91fd8341f727f32291a5e707e49283d131839cad993bc685170051294b1859d0f94871d51225ca1272395ff1d011692632a0428a4237cc1db670c5c7f99561981fa148a392f229c22aef0a830fe8ae59ad18d6b935ab13f3d7a15631b07a420f4541b0870c1ea3d1c4047977cea7277610693e2c7edc16eb0bcf12"
	rsaN = "109120132967399429278860960508995541528237502902798129123468757937266291492576446330739696001110603907230888610072655818825358503429057592827629436413108566029093628212635953836686562675849720620786279431090218017681061521755056710823876476444260558147179707119674283982419152118103759076030616683978566631413"
)

func TestRSADecryptVector(t *testing.T) {
	r := DefaultRSA()
	n, _ := new(big.Int).SetString(rsaN, 10)
	pub := r.PublicKey()
	if new(big.Int).SetBytes(pub[:]).Cmp(n) != 0 {
		t.Fatal("PublicKey is not the module of the 8.60")
	}
	if n.BitLen() != 1024 {
		t.Fatalf("module of %d bits", n.BitLen())
	}

	block := unhex(t, rsaC) // Generated with the public exponent 65537.
	r.Decrypt(block)
	if got := hex.EncodeToString(block); got != rsaM {
		t.Fatalf("deciphered = %s", got)
	}

	for _, first := range []byte{0, 1} {
		m := make([]byte, 128)
		for i := range m {
			m[i] = byte(i*5 + 1)
		}
		m[0] = first
		if first == 0 {
			m[1] = 0
		}
		c := append([]byte(nil), m...)
		r.EncryptPublic(c)
		r.Decrypt(c)
		if !bytes.Equal(c, m) {
			t.Fatalf("round trip failed (first byte %d)", first)
		}
	}
}

func TestRSADecryptMessage(t *testing.T) {
	r := DefaultRSA()
	m := NewNetworkMessage()
	body := m.BodyBuffer()
	copy(body, []byte{0x0A, 0x02, 0x00, 0x5C, 0x21})
	copy(body[5:], unhex(t, rsaC))
	m.SetReceived(5 + 128)
	m.Skip(1)
	_ = m.GetU16()
	_ = m.GetU16()
	if err := m.RSADecrypt(r); err != nil {
		t.Fatal(err)
	}
	if got := m.GetU32(); got != 0x44332211 {
		t.Fatalf("first u32 of the key = %#x", got)
	}

	m2 := NewNetworkMessage()
	m2.SetReceived(5 + 127)
	m2.Skip(5)
	if err := m2.RSADecrypt(r); err != ErrRSASize {
		t.Fatalf("expected ErrRSASize, came %v", err)
	}

	blk := make([]byte, 128)
	blk[0] = 1
	r.EncryptPublic(blk)
	m3 := NewNetworkMessage()
	copy(m3.BodyBuffer(), blk)
	m3.SetReceived(128)
	m3.Skip(0)
	if err := m3.RSADecrypt(r); err != ErrRSAFirstByte {
		t.Fatalf("expected ErrRSAFirstByte, came %v", err)
	}
}

func TestMRConfiguredRSA(t *testing.T) {
	t.Run("r3777 fallback", func(t *testing.T) {
		for _, public := range []string{"", "65537"} {
			key, err := NewConfiguredRSA("", "", public, "", "")
			if err != nil {
				t.Fatal(err)
			}
			if key.PublicKey() != DefaultRSA().PublicKey() {
				t.Fatal("fallback modulus differs from r3777")
			}
			block := unhex(t, rsaC)
			if err := key.Decrypt(block); err != nil || hex.EncodeToString(block) != rsaM {
				t.Fatalf("r3777 vector: %v", err)
			}
		}
	})
	t.Run("custom exponent and modulus", func(t *testing.T) {
		generated, err := rsa.GenerateKey(rand.Reader, 1024)
		if err != nil {
			t.Fatal(err)
		}
		p, q := generated.Primes[0], generated.Primes[1]
		one := big.NewInt(1)
		phi := new(big.Int).Mul(new(big.Int).Sub(p, one), new(big.Int).Sub(q, one))
		e := big.NewInt(3)
		for new(big.Int).ModInverse(e, phi) == nil {
			e.Add(e, big.NewInt(2))
		}
		d := new(big.Int).ModInverse(e, phi)
		key, err := NewConfiguredRSA(p.String(), q.String(), e.String(), generated.N.String(), d.String())
		if err != nil {
			t.Fatal(err)
		}
		modulus := key.PublicKey()
		if !bytes.Equal(modulus[:], generated.N.Bytes()) {
			t.Fatal("wrong modulus")
		}

		plain := unhex(t, rsaM)
		block := append([]byte(nil), plain...)
		key.EncryptPublic(block)
		m := new(big.Int).SetBytes(plain)
		want := m.Exp(m, e, generated.N).FillBytes(make([]byte, RSABlockSize))
		if !bytes.Equal(block, want) {
			t.Fatal("wrong public exponent")
		}
		if err := key.Decrypt(block); err != nil || !bytes.Equal(block, plain) {
			t.Fatalf("custom key round-trip: %v", err)
		}
	})

	for _, tc := range []struct {
		name, p, q, public, modulus, d string
	}{
		{name: "prime one", q: "1"},
		{name: "key too short", p: "3", q: "11", d: "7"},
		{name: "invalid exponent", public: "-1"},
		{name: "inconsistent exponent", public: "257"},
		{name: "inconsistent modulus", modulus: "123"},
		{name: "inconsistent private exponent", d: "1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := NewConfiguredRSA(tc.p, tc.q, tc.public, tc.modulus, tc.d); err == nil {
				t.Fatal("accepted invalid RSA configuration")
			}
		})
	}
}

func TestRSAFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "key.pem")
	if err := os.WriteFile(p, []byte(DefaultRSAP+"\n"+DefaultRSAQ+"\n"+DefaultRSAD+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r, err := LoadRSAFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if r.PublicKey() != DefaultRSA().PublicKey() {
		t.Fatal("read key of the file difere")
	}
	if _, err := NewRSA("x", "1", "2"); err == nil {
		t.Fatal("invalid number should fail")
	}
}

func TestOutputFrameGolden(t *testing.T) {
	build := func() *OutputMessage {
		o := GetOutputMessage()
		o.PutU8(0x0A)
		o.PutString("abc")
		o.PutU32(0xDEADBEEF)
		return o
	}
	cases := []struct {
		name string
		f    SendFlags
		want string
	}{
		{"xtea+adler", SendFlags{Encrypt: true, Checksum: true, Key: testKey}, "14005107ed3e63c6ab1b4b49873d89e4c71868a2694a"},
		{"adler", SendFlags{Checksum: true}, "1000760413100a000a0300616263efbeadde"},
		{"size", SendFlags{}, "0a000a0300616263efbeadde"},
		{"raw", SendFlags{Raw: true}, "0a0300616263efbeadde"},
	}
	for _, c := range cases {
		o := build()
		if got := hex.EncodeToString(o.Finish(c.f)); got != c.want {
			t.Errorf("%s: %s, expected %s", c.name, got, c.want)
		}
		o.Release()
	}

	// The game challenge carries a checksum before switching to XTEA.
	o := GetOutputMessage()
	o.PutU8(0x1F)
	o.PutU16(0x1234)
	o.PutU16(0)
	o.PutU8(0x56)
	if got := hex.EncodeToString(o.Finish(SendFlags{Checksum: true})); got != "0c00c200940206001f3412000056" {
		t.Errorf("challenge: %s", got)
	}
	o.Release()
}

func TestFrameRoundTrip(t *testing.T) {
	for n := 0; n < 40; n++ {
		o := GetOutputMessage()
		payload := make([]byte, n)
		for i := range payload {
			payload[i] = byte(i + n)
			o.PutU8(payload[i])
		}
		frame := o.Finish(SendFlags{Encrypt: true, Checksum: true, Key: testKey})
		total := int(binary.LittleEndian.Uint16(frame))
		if total != len(frame)-2 {
			t.Fatalf("n=%d: external size %d, frame %d", n, total, len(frame))
		}
		if (total-4)%8 != 0 {
			t.Fatalf("n=%d: encrypted part %d is not multiple of 8", n, total-4)
		}
		if binary.LittleEndian.Uint32(frame[2:]) != AdlerChecksum(frame[6:]) {
			t.Fatalf("n=%d: wrong Adler", n)
		}
		in := NewNetworkMessage()
		copy(in.BodyBuffer(), frame[2:])
		in.SetReceived(total)
		if in.PeekU32() != AdlerChecksum(frame[6:]) {
			t.Fatal("checksum peek")
		}
		in.Skip(4)
		if err := in.XTEADecrypt(testKey); err != nil {
			t.Fatalf("n=%d: %v", n, err)
		}
		if in.Remaining() != n {
			t.Fatalf("n=%d: %d bytes remaining", n, in.Remaining())
		}
		for i := 0; i < n; i++ {
			if v := in.GetU8(); v != payload[i] {
				t.Fatalf("n=%d byte %d = %d", n, i, v)
			}
		}
		if in.Overrun() {
			t.Fatalf("n=%d: Overrun without reason", n)
		}
		o.Release()
	}
}

func TestXTEADecryptRejects(t *testing.T) {
	m := NewNetworkMessage()
	m.SetReceived(4 + 7)
	m.Skip(4)
	if err := m.XTEADecrypt(testKey); err != ErrXTEASize {
		t.Fatalf("7 bytes: %v", err)
	}
	m.SetReceived(4)
	m.Skip(4)
	if err := m.XTEADecrypt(testKey); err != ErrXTEASize {
		t.Fatalf("0 bytes: %v", err)
	}
	blk := make([]byte, 8)
	binary.LittleEndian.PutUint16(blk, 7)
	XTEAEncryptBlocks(blk, testKey)
	m.ResetTo(2)
	copy(m.BodyBuffer(), blk)
	m.SetReceived(8)
	if err := m.XTEADecrypt(testKey); err != ErrXTEAInnerSize {
		t.Fatalf("inner 7: %v", err)
	}
	blk = make([]byte, 8)
	binary.LittleEndian.PutUint16(blk, 6)
	XTEAEncryptBlocks(blk, testKey)
	copy(m.BodyBuffer(), blk)
	m.SetReceived(8)
	if err := m.XTEADecrypt(testKey); err != nil || m.Remaining() != 6 {
		t.Fatalf("inner 6: %v, remaining %d", err, m.Remaining())
	}
}

func TestXTEADecryptPayloadBounds(t *testing.T) {
	const checksumSize = 4
	const maxCipherSize = (MaxSize - 16 - 1 - checksumSize) / 8 * 8 // Largest r3777 receive frame with Adler.
	m := NewNetworkMessage()
	for _, n := range []int{1, 7, 9, 15, 17, maxCipherSize + 1} {
		m.SetReceived(checksumSize + n)
		m.Skip(checksumSize)
		start, end := m.Position(), m.End()
		if err := m.XTEADecrypt(testKey); err != ErrXTEASize || m.Position() != start || m.End() != end {
			t.Errorf("ciphertext length %d: err=%v pos=%d end=%d", n, err, m.Position(), m.End())
		}
	}
	for _, tc := range []struct {
		name       string
		cipherSize int
		payload    []byte
	}{
		{"empty", 8, nil},
		{"minimum", 8, []byte{0x35}},
		{"maximum", maxCipherSize, bytes.Repeat([]byte{0xA5, 0x5A}, (maxCipherSize-2)/2)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cipher := bytes.Repeat([]byte{0x33}, tc.cipherSize)
			binary.LittleEndian.PutUint16(cipher, uint16(len(tc.payload)))
			copy(cipher[2:], tc.payload)
			XTEAEncryptBlocks(cipher, testKey)
			copy(m.BodyBuffer()[checksumSize:], cipher)
			m.SetReceived(checksumSize + len(cipher))
			m.Skip(checksumSize)
			if err := m.XTEADecrypt(testKey); err != nil || m.Remaining() != len(tc.payload) {
				t.Fatalf("err=%v remaining=%d, want %d", err, m.Remaining(), len(tc.payload))
			}
			if got := m.GetRaw(); got != string(tc.payload) || m.Overrun() {
				t.Fatalf("invalid decrypted payload of %d bytes", len(got))
			}
			if got := m.GetU8(); got != 0 || !m.Overrun() {
				t.Fatalf("read past payload: byte=%#x overrun=%v", got, m.Overrun())
			}
		})
	}
}

func TestReadWrite(t *testing.T) {
	o := NewNetworkMessage()
	o.PutU8(0xAB)
	o.PutI8(-2)
	o.PutU16(0xBEEF)
	o.PutU32(0x01020304)
	o.PutString("olá\x00lixo") // c_str() stops at the first NUL.
	o.PutStringRaw("xyz")
	o.PutPosition(position.Position{X: 32000, Y: 31000, Z: 7})
	o.PutPadding(3)
	got := o.Payload()
	exp := []byte{0xAB, 0xFE, 0xEF, 0xBE, 4, 3, 2, 1}
	exp = append(exp, 4, 0)
	exp = append(exp, "olá"...) // This UTF-8 input occupies four bytes.
	exp = append(exp, "xyz"...)
	exp = append(exp, 0x00, 0x7D, 0x18, 0x79, 7)
	exp = append(exp, 0x33, 0x33, 0x33)
	if !bytes.Equal(got, exp) {
		t.Fatalf("payload\n got %x\nwant %x", got, exp)
	}
	if o.Size() != uint16(len(exp)) {
		t.Fatalf("Size = %d", o.Size())
	}

	in := NewNetworkMessage()
	copy(in.BodyBuffer(), got[:len(got)-3])
	in.SetReceived(len(got) - 3)
	in.Skip(0)
	if v := in.GetU8(); v != 0xAB {
		t.Fatal(v)
	}
	if v := in.GetI8(); v != -2 {
		t.Fatal(v)
	}
	if v := in.GetU16(); v != 0xBEEF {
		t.Fatal(v)
	}
	if v := in.PeekU32(); v != 0x01020304 {
		t.Fatal(v)
	}
	if v := in.GetU32(); v != 0x01020304 {
		t.Fatal(v)
	}
	if s := in.PeekString(); s != "olá" {
		t.Fatalf("peek %q", s)
	}
	if s := in.GetString(); s != "olá" {
		t.Fatalf("string %q", s)
	}
	if s := in.GetStringN(3); s != "xyz" {
		t.Fatalf("stringN %q", s)
	}
	if p := in.GetPosition(); p != (position.Position{X: 32000, Y: 31000, Z: 7}) {
		t.Fatalf("position %+v", p)
	}
	if in.Remaining() != 0 || in.Overrun() {
		t.Fatalf("remaining %d, overrun %v", in.Remaining(), in.Overrun())
	}
	// Reads past the end set Overrun. Skip does not.
	in.Skip(5)
	if in.Overrun() {
		t.Fatal("Skip set Overrun")
	}
	if in.GetU32() != 0 || !in.Overrun() {
		t.Fatal("read past the end should return 0 and Overrun")
	}
	if in.GetString() != "" || in.GetU8() != 0 {
		t.Fatal("after Overrun everything returns zero")
	}
}

func TestGetPositionSignedZ(t *testing.T) {
	cases := []struct {
		wireZ byte
		wantZ uint16
	}{
		{0x7F, 0x007F},
		{0x80, 0xFF80},
		{0xFF, 0xFFFF},
	}
	for _, c := range cases {
		in := NewNetworkMessage()
		body := []byte{0x34, 0x92, 0x78, 0xD6, c.wireZ, 0xA5}
		copy(in.BodyBuffer(), body)
		in.SetReceived(len(body))
		want := position.Position{X: 0x9234, Y: 0xD678, Z: c.wantZ}
		if got := in.GetPosition(); got != want {
			t.Errorf("Z in the packet %#02x: position = (%#04x, %#04x, %#04x), expected (%#04x, %#04x, %#04x)",
				c.wireZ, got.X, got.Y, got.Z, want.X, want.Y, want.Z)
		}
		if next := in.GetU8(); next != 0xA5 || in.Remaining() != 0 || in.Overrun() {
			t.Errorf("Z in the packet %#02x: next byte = %#02x, remain %d, overrun = %v",
				c.wireZ, next, in.Remaining(), in.Overrun())
		}
	}
}

func TestGetRawAndStringBounds(t *testing.T) {
	in := NewNetworkMessage()
	copy(in.BodyBuffer(), []byte{0xFF, 0x7F, 'a', 'b'})
	in.SetReceived(4)
	if s := in.GetString(); s != "" || !in.Overrun() {
		t.Fatalf("greater string that the message: %q overrun=%v", s, in.Overrun())
	}
	in2 := NewNetworkMessage()
	copy(in2.BodyBuffer(), []byte("info"))
	in2.SetReceived(4)
	if s := in2.GetStringN(4); s != "info" {
		t.Fatal(s)
	}
	in3 := NewNetworkMessage()
	copy(in3.BodyBuffer(), []byte("resto"))
	in3.SetReceived(5)
	if s := in3.GetRaw(); s != "resto" {
		t.Fatal(s)
	}
}

func TestPutLimits(t *testing.T) {
	o := NewNetworkMessage()
	o.PutString(string(bytes.Repeat([]byte{'a'}, 8193)))
	if o.Size() != 0 {
		t.Fatalf("string of 8193 wrote %d bytes", o.Size())
	}
	o.PutString(string(bytes.Repeat([]byte{'a'}, 8192)))
	if o.Size() != 8194 {
		t.Fatalf("string of 8192: %d", o.Size())
	}
	// Writes beyond hasSpace are silently discarded.
	for i := 0; i < MaxSize; i++ {
		o.PutU8(1)
	}
	if int(o.Size()) != MaxSize-16-CryptoHeaderSize-1 {
		t.Fatalf("limit of write: %d", o.Size())
	}
	before := o.Size()
	o.PutU32(7)
	o.PutString("x")
	if o.Size() != before {
		t.Fatal("wrote past the limit")
	}
}

func TestOutputFinishNearLimit(t *testing.T) {
	// Even at maximum payload size, XTEA padding still fits.
	o := GetOutputMessage()
	for i := 0; i < MaxSize; i++ {
		o.PutU8(2)
	}
	frame := o.Finish(SendFlags{Encrypt: true, Checksum: true, Key: testKey})
	if (len(frame)-6)%8 != 0 || int(binary.LittleEndian.Uint16(frame)) != len(frame)-2 {
		t.Fatalf("invalid frame: %d bytes", len(frame))
	}
	o.Release()
}

// GetString, GetRaw and GetPosition copy. Buffer and Bytes alias pooled storage.
func TestGettersCopyButBytesAlias(t *testing.T) {
	m := NewNetworkMessage()
	copy(m.BodyBuffer(), []byte{5, 0, 'h', 'e', 'l', 'l', 'o', 'r', 'e', 's', 't'})
	m.SetReceived(11)
	alias := m.Bytes(4, 5)
	s := m.GetString()
	raw := m.GetRaw()
	for i := range m.Buffer() {
		m.Buffer()[i] = 0xDD
	}
	if s != "hello" || raw != "rest" {
		t.Fatalf("the copies changed: %q %q", s, raw)
	}
	if !bytes.Equal(alias, bytes.Repeat([]byte{0xDD}, 5)) {
		t.Fatalf("Bytes should point to the buffer: %x", alias)
	}
}
