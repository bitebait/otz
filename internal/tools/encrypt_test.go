// SPDX-License-Identifier: GPL-3.0-or-later

package tools

import (
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/enums"
)

const paddingOracleInput = "\x00a\xc3\xa9\xff"

var encryptOracle = []struct {
	in                        string
	md5, sha1, sha256, sha512 string
}{
	{"",
		"d41d8cd98f00b204e9800998ecf8427e",
		"da39a3ee5e6b4b0d3255bfef95601890afd80709",
		"e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855",
		"cf83e1357eefb8bdf1542850d66d8007d620e4050b5715dc83f4a921d36ce9ce47d0d13c5d85f2b0ff8318d2877eec2f63b931bd47417a81a538327af927da3e"},
	{"1",
		"c4ca4238a0b923820dcc509a6f75849b",
		"356a192b7913b04c54574d18c28d46e6395428ab",
		"6b86b273ff34fce19d6b804eff5a3f5747ada4eaa22f1d49c01e52ddb7875b4b",
		"4dff4ea340f0a823f15d3f4f01ab62eae0e5da579ccb851f8db9dfe84c58b2b37b89903a740e1ee172da793a6e79d560e5f7f9bd058a12a280433ed6fa46510a"},
	{"abc",
		"900150983cd24fb0d6963f7d28e17f72",
		"a9993e364706816aba3e25717850c26c9cd0d89d",
		"ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad",
		"ddaf35a193617abacc417349ae20413112e6fa4e89a97ea20a9eeee64b55d39a2192992a274fc1a836ba3c23a3feebbd454d4423643ce80e2a9ac94fa54ca49f"},
	{"The quick brown fox jumps over the lazy dog",
		"9e107d9d372bb6826bd81d3542a419d6",
		"2fd4e1c67a2d28fced849ee1bb76e7391b93eb12",
		"d7a8fbb307d7809469ca9abcb0082e4f8d5651e46d3cdb762d02d0bf37c9e592",
		"07e547d9586f6a73f73fbac0435ed76951218fb7d0c8d788a309d785436bbb642e93a252a954f23912547d1e8a3b5ed6e1bfd7097821233fa0538f3db854fee6"},
	{"senha\xe7\xe3o\xff\xf7",
		"a34c02782b9eef127fcf5aef723bd812",
		"f1dae53145b2ba552c59169726ae0ea6c18c21b7",
		"d4843038d98c15c51a864f56aa3c0f37f891f02d2359a038cfe02ccbaa4412ca",
		"6f8bd0163bbcb0c1dbce8c61da15466fac22c229b4274f012c0b00a5edd9452c205885a7235628481aa757a039b3f06cb8e38efcacf4ce52665ad3a40a3ae29d"},
	{"a\x00b",
		"70350f6027bce3713f6b76473084309b",
		"4a3dec2d1f8245280855c42db0ee4239f917fdb8",
		"59b271ae1bbcb1d31d41929817f4b16fb439eb4f31520b5ad1d5ce98920a7138",
		"48dd66f05b49586e072c9f3485a10982231e246b46fd5eb1765721c855610c5a81744d49b1cc7ffeeed783f6819fd3702d659ce14b5b9b4f5d14f2e05cc375b5"},
	{"abcdbcdecdefdefgefghfghighijhijkijkljklmklmnlmnomnopnopq",
		"8215ef0796a20bcaaae116d3876c664a",
		"84983e441c3bd26ebaae4aa1f95129e5e54670f1",
		"248d6a61d20638b8e5c026930c3e6039a33ce45964ff2167f6ecedd419db06c1",
		"204a8fc6dda82f0a0ced7beb8e08a41657c16ef468b228a8279be331a703c33596fd15c13b1b07f9aa1d3bea57789ca031ad85c7a71dd70354ec631238ca3445"},
	// The digest fixtures cover both sides of the hash padding boundaries.
	{strings.Repeat(paddingOracleInput, 11),
		"1c29933c48c0b837c83d31fea950518b",
		"57f877de61e1f96dc83f9eb94ae8bfc529c73b88",
		"8ac0f17421ac8c333653280f89adde6f912fe3e28660bb9b3f090419430d9864",
		"554cce7a5d3a612438d37ea70c1863cb20ca93dde6111cab830cb8818262cf936a1812203d384ae7fce90743e778328137c7c119b5a56b8896cbcce1e83a18f6"},
	{strings.Repeat(paddingOracleInput, 11) + paddingOracleInput[:1],
		"9891d6bb9f6ce062d233b02f29ba44ec",
		"6b370909f692e919c1f64cd52834feeadfc7e423",
		"2e62362282e2ae06c5b5784251ec64125683479aea2f508bdf4e10b94bba9122",
		"a87126ee8da7424606c3a6ca3cbd8c4a926a344104e03d3762f8ebc41b88c211cff41a7dbbe40da565eb31d9ea2af74cc143c43148c6cf19fb53ae0123bab03c"},
	{strings.Repeat(paddingOracleInput, 22) + paddingOracleInput[:1],
		"d128619c6c32b51d9a4b3f606ee5c9a9",
		"30acd1fb732c58eff96c2f824516a4fc72da2e51",
		"0d7cc1bb0c7be4a64bcc676ae162536d83995b2d994fa5ddee032ca7ea18a859",
		"820be64528a4239a9460dbc62827aeaf9e1d97debac5f236bdc70105ff2acff33f3605aa5bee14854ae020c0734d6e2d0f1b989bdc8031ac4cc12a8b63ce8303"},
	{strings.Repeat(paddingOracleInput, 22) + paddingOracleInput[:2],
		"4d31742e0fa7bb4e34d9322442a09db8",
		"583788e52c674d691bdd52d299e8c7b59fe467eb",
		"d198519229f97c8dac637b5b41e76721a096e68093960cd2583a8bf48a9adc76",
		"d4abfedab501ea513ed529e334f62774fc7f4e726be8dc5e327abef434870a3ecc6e8b3727d62a655fedf355aa0762d1845dab64ca535e5d2cfa832e3bceb331"},
	{strings.Repeat("a", 1000),
		"cabe45dcc9ae5b66ba86600cca6b8ba8",
		"291e9a6c66994949b57ba5e650361e98fc36b1ba",
		"41edece42d63e8d9bf515a9ba6932e1c20cbc9f5a5d134645adb5db1b9737ea3",
		"67ba5535a46e3f86dbfbed8cbbaf0125c76ed549ff8b0b9e03e0c88cf90fa634fa7b12b47d77b694de488ace8d9a65967dc96df599727d3292a8d9d447709c97"},
}

const upcharOracle = "000102030405060708090A0B0C0D0E0F101112131415161718191A1B1C1D1E1F202122232425262728292A2B2C2D2E2F303132333435363738393A3B3C3D3E3F404142434445464748494A4B4C4D4E4F505152535455565758595A5B5C5D5E5F604142434445464748494A4B4C4D4E4F505152535455565758595A7B7C7D7E7F808182838485868788898A8B8C8D8E8F909192939495969798999A9B9C9D9E9FA0A1A2A3A4A5A6A7A8A9AAABACADAEAFB0B1B2B3B4B5B6B7B8B9BABBBCBDBEBFC0C1C2C3C4C5C6C7C8C9CACBCCCDCECFD0D1D2D3D4D5D6D7D8D9DADBDCDDDEDFC0C1C2C3C4C5C6C7C8C9CACBCCCDCECFD0D1D2D3D4D5D6D7D8D9DADBDCDDDEDF"

type encKind struct {
	typ    enums.Encryption
	name   string
	digits int
	hash   func(plain string, upper bool) string
	pick   func(i int) string
}

func encKinds() []encKind {
	return []encKind{
		{enums.ENCRYPTION_MD5, "md5", 32, TransformToMD5, func(i int) string { return encryptOracle[i].md5 }},
		{enums.ENCRYPTION_SHA1, "sha1", 40, TransformToSHA1, func(i int) string { return encryptOracle[i].sha1 }},
		{enums.ENCRYPTION_SHA256, "sha256", 64, TransformToSHA256, func(i int) string { return encryptOracle[i].sha256 }},
		{enums.ENCRYPTION_SHA512, "sha512", 128, TransformToSHA512, func(i int) string { return encryptOracle[i].sha512 }},
	}
}

func TestEncryptHashesMatchOracle(t *testing.T) {
	for _, k := range encKinds() {
		for i, c := range encryptOracle {
			lower := k.pick(i)
			upper := strings.ToUpper(lower)
			if len(lower) != k.digits {
				t.Fatalf("table %s[%d]: %d digits", k.name, i, len(lower))
			}
			if got := k.hash(c.in, false); got != lower {
				t.Errorf("Transform %s(%q, false) = %s, oracle %s", k.name, c.in, got, lower)
			}
			if got := k.hash(c.in, true); got != upper {
				t.Errorf("Transform %s(%q, true) = %s, oracle %s", k.name, c.in, got, upper)
			}
			if got := Encrypt(c.in, k.typ, false); got != lower {
				t.Errorf("Encrypt %s(%q, false) = %s", k.name, c.in, got)
			}
			if got := Encrypt(c.in, k.typ, true); got != upper {
				t.Errorf("Encrypt %s(%q, true) = %s", k.name, c.in, got)
			}
		}
	}
}

func TestEncryptPlainAndUnknownTypes(t *testing.T) {
	for _, typ := range []enums.Encryption{enums.ENCRYPTION_PLAIN, 5, 99, -1} {
		if got := Encrypt("Abc12", typ, false); got != "Abc12" {
			t.Errorf("type %d, lowercase: %q", typ, got)
		}
		if got := Encrypt("Abc12", typ, true); got != "ABC12" {
			t.Errorf("type %d, uppercase: %q", typ, got)
		}
	}

	for c := 0; c < 256; c++ {
		want := byte(hexVal(upcharOracle[2*c])<<4 | hexVal(upcharOracle[2*c+1]))
		if got := Encrypt(string([]byte{byte(c)}), enums.ENCRYPTION_PLAIN, true); len(got) != 1 || got[0] != want {
			t.Errorf("upchar(0x%02X) = % X, original 0x%02X", c, []byte(got), want)
		}
	}

	if got := Encrypt("senha\xe7\xe3o\xff\xf7", enums.ENCRYPTION_PLAIN, true); got != "SENHA\xc7\xc3O\xdf\xd7" {
		t.Errorf("Latin-1: % X", []byte(got))
	}
}

func TestEncryptTest(t *testing.T) {
	for _, k := range encKinds() {
		for i, c := range encryptOracle {
			lower := k.pick(i)
			upper := strings.ToUpper(lower)
			mixed := []byte(lower)
			for j := 0; j < len(mixed); j += 2 {
				mixed[j] = strings.ToUpper(string(mixed[j]))[0]
			}
			for _, h := range []string{lower, upper, string(mixed)} {
				if !EncryptTest(c.in, h, k.typ) {
					t.Errorf("%s(%q): hash %s should match", k.name, c.in, h)
				}
			}
			bad := []byte(upper)
			bad[len(bad)-1] ^= 1
			wrong := []string{string(bad), "", upper[:len(upper)-1], upper + "0", c.in + "x", strings.Repeat("0", k.digits)}
			for _, h := range wrong {
				if EncryptTest(c.in, h, k.typ) {
					t.Errorf("%s(%q): hash wrong %q accepted", k.name, c.in, h)
				}
			}
			if EncryptTest(c.in+"x", lower, k.typ) || EncryptTest("x"+c.in, upper, k.typ) {
				t.Errorf("%s(%q): password accepted wrong", k.name, c.in)
			}
		}
	}
}

func TestEncryptTestPlainIgnoresCase(t *testing.T) {
	ok := [][2]string{{"Senha1", "sENHA1"}, {"abc", "ABC"}, {"", ""}, {"a\xe7\xe3o", "A\xc7\xc3O"}, {"\xff", "\xdf"}}
	for _, c := range ok {
		if !EncryptTest(c[0], c[1], enums.ENCRYPTION_PLAIN) || !EncryptTest(c[1], c[0], enums.ENCRYPTION_PLAIN) {
			t.Errorf("plain %q × %q should match", c[0], c[1])
		}
	}
	bad := [][2]string{{"abc", "abd"}, {"abc", "abcd"}, {"abc", ""}, {"", "x"}, {"\xe7", "\xe8"}, {"\xdf", "\xde"}}
	for _, c := range bad {
		if EncryptTest(c[0], c[1], enums.ENCRYPTION_PLAIN) {
			t.Errorf("plain %q × %q should not match", c[0], c[1])
		}
	}

	if EncryptTest("abc", "abc", enums.ENCRYPTION_SHA1) {
		t.Error("sha1: a plaintext password was accepted in place of the hash")
	}
}

func BenchmarkEncryptTestSHA1(b *testing.B) {
	h := encryptOracle[2].sha1
	for i := 0; i < b.N; i++ {
		if !EncryptTest("abc", h, enums.ENCRYPTION_SHA1) {
			b.Fatal("hash does not match")
		}
	}
}
