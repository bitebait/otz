// SPDX-License-Identifier: GPL-3.0-or-later

package netmsg

import (
	"crypto/rand"
	"crypto/rsa"
	"errors"
	"math/big"
	"os"
	"strings"
)

// RSABlockSize is the ciphertext and plaintext size of one login block.
const RSABlockSize = 128

// r3777 decimal RSA parameters.
const (
	DefaultRSAP = "14299623962416399520070177382898895550795403345466153217470516082934737582776038882967213386204600674145392845853859217990626450972452084065728686565928113"
	DefaultRSAQ = "7630979195970404721891201847792002125535401292779123937207447574596692788513647179235335529307251350570728407373705564708871762033017096809910315212884101"
	DefaultRSAD = "46730330223584118622160180015036832148732986808519344675210555262940258739805766860224610646919605860206328024326703361630109888417839241959507572247284807035235569619173792292786907845791904955103601652822519121908367187885509270025388641700821735345222087940578381210879116823013776808975766851829020659073"
)

// RSAPublicExponent is used when a key does not configure another public exponent.
const RSAPublicExponent = 65537

// RSA is the private key that decrypts a login block.
type RSA struct {
	p, q, d, u, dp, dq, mod *big.Int
	configuredExponent      *big.Int
}

var (
	//lint:ignore ST1005 Preserve the r3777 diagnostic emitted by protocol callers.
	ErrRSASize = errors.New("Not valid packet size")
	//lint:ignore ST1005 Preserve the r3777 diagnostic emitted by protocol callers.
	ErrRSAFirstByte = errors.New("First byte != 0")
)

func rsaDecimal(s string) (*big.Int, bool) {
	return new(big.Int).SetString(strings.Join(strings.Fields(s), ""), 10)
}

// NewRSA accepts decimal parameters with whitespace, as mpz_set_str does.
func NewRSA(p, q, d string) (*RSA, error) {
	r := &RSA{}
	var ok1, ok2, ok3 bool
	r.p, ok1 = rsaDecimal(p)
	r.q, ok2 = rsaDecimal(q)
	r.d, ok3 = rsaDecimal(d)
	one := big.NewInt(1)
	if !ok1 || !ok2 || !ok3 || r.p.Cmp(one) <= 0 || r.q.Cmp(one) <= 0 || r.d.Sign() <= 0 {
		return nil, errors.New("netmsg: invalid RSA number")
	}
	r.mod = new(big.Int).Mul(r.p, r.q)
	if r.mod.BitLen() > RSABlockSize*8 {
		return nil, errors.New("netmsg: RSA modulus exceeds the 128-byte block")
	}
	pm1 := new(big.Int).Sub(r.p, one)
	qm1 := new(big.Int).Sub(r.q, one)
	r.u = new(big.Int).ModInverse(r.p, r.q)
	if r.u == nil {
		return nil, errors.New("netmsg: RSA p has no inverse mod q")
	}
	r.dp = new(big.Int).Mod(r.d, pm1)
	r.dq = new(big.Int).Mod(r.d, qm1)
	return r, nil
}

// NewConfiguredRSA fills empty fields from the r3777 key or the computed modulus.
func NewConfiguredRSA(p, q, public, modulus, d string) (*RSA, error) {
	if strings.TrimSpace(p) == "" {
		p = DefaultRSAP
	}
	if strings.TrimSpace(q) == "" {
		q = DefaultRSAQ
	}
	if strings.TrimSpace(d) == "" {
		d = DefaultRSAD
	}
	r, err := NewRSA(p, q, d)
	if err != nil {
		return nil, err
	}
	if (r.mod.BitLen()+7)/8 != RSABlockSize {
		return nil, errors.New("netmsg: RSA modulus must fill the 128-byte block")
	}
	if strings.TrimSpace(modulus) != "" {
		n, ok := rsaDecimal(modulus)
		if !ok || n.Cmp(r.mod) != 0 {
			return nil, errors.New("netmsg: RSA modulus must equal prime1 times prime2")
		}
	}
	e := big.NewInt(RSAPublicExponent)
	if strings.TrimSpace(public) != "" {
		var ok bool
		e, ok = rsaDecimal(public)
		if !ok || e.Sign() <= 0 || e.BitLen() > 31 {
			return nil, errors.New("netmsg: invalid RSA public exponent")
		}
	}
	key := rsa.PrivateKey{
		PublicKey: rsa.PublicKey{N: r.mod, E: int(e.Int64())},
		D:         r.d,
		Primes:    []*big.Int{r.p, r.q},
	}
	if err := key.Validate(); err != nil {
		return nil, errors.New("netmsg: inconsistent RSA key")
	}
	r.configuredExponent = e
	return r, nil
}

// DefaultRSA returns the built-in key shared by the protocols. A failure to parse the embedded decimals cannot run, so it panics.
func DefaultRSA() *RSA {
	r, err := NewRSA(DefaultRSAP, DefaultRSAQ, DefaultRSAD)
	if err != nil {
		panic(err)
	}
	return r
}

// LoadRSAFile reads decimal p, q and d on separate lines.
func LoadRSAFile(path string) (*RSA, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	lines := strings.Split(string(b), "\n")
	if len(lines) < 3 {
		return nil, errors.New("netmsg: RSA key file needs 3 lines (p, q, d)")
	}
	return NewRSA(lines[0], lines[1], lines[2])
}

// Decrypt operates in place on one 128-byte big-endian block.
func (r *RSA) Decrypt(block []byte) error {
	if len(block) < RSABlockSize {
		return ErrRSASize
	}
	block = block[:RSABlockSize]
	c := new(big.Int).SetBytes(block)
	var unblind *big.Int
	if r.configuredExponent != nil {
		// Blind client-chosen bases before applying the private CRT key.
		for unblind == nil {
			blind, err := rand.Int(rand.Reader, r.mod)
			if err != nil {
				return errors.New("netmsg: unable to randomize RSA ciphertext")
			}
			unblind = new(big.Int).ModInverse(blind, r.mod)
			if unblind != nil {
				c.Mul(c, blind.Exp(blind, r.configuredExponent, r.mod))
				c.Mod(c, r.mod)
			}
		}
	}

	v1 := new(big.Int).Exp(new(big.Int).Mod(c, r.p), r.dp, r.p)
	v2 := new(big.Int).Exp(new(big.Int).Mod(c, r.q), r.dq, r.q)

	u2 := new(big.Int).Sub(v2, v1)
	u2.Mul(u2, r.u)
	u2.Mod(u2, r.q) // big.Int.Mod uses a nonnegative remainder, as mpz_mod does.

	u2.Mul(u2, r.p)
	m := u2.Add(u2, v1)
	if unblind != nil {
		m.Mul(m, unblind).Mod(m, r.mod)
	}
	// The result is left-padded to 128 bytes.
	m.FillBytes(block)
	return nil
}

// PublicKey returns the big-endian modulus in a 128-byte block.
func (r *RSA) PublicKey() [RSABlockSize]byte {
	var out [RSABlockSize]byte
	r.mod.FillBytes(out[:])
	return out
}

// EncryptPublic replaces the first block with its public-exponent encryption. A shorter slice is left unchanged.
func (r *RSA) EncryptPublic(block []byte) {
	if len(block) < RSABlockSize {
		return
	}
	block = block[:RSABlockSize]
	m := new(big.Int).SetBytes(block)
	e := r.configuredExponent
	if e == nil {
		e = big.NewInt(RSAPublicExponent)
	}
	c := m.Exp(m, e, r.mod)
	c.FillBytes(block)
}

// RSADecrypt requires one full block and consumes its leading zero byte.
func (m *NetworkMessage) RSADecrypt(r *RSA) error {
	if m.Remaining() != RSABlockSize {
		return ErrRSASize
	}
	if err := r.Decrypt(m.buf[m.pos:m.end]); err != nil {
		return err
	}
	if m.GetU8() != 0 {
		return ErrRSAFirstByte
	}
	return nil
}
