package protoadmin

import (
	"crypto/rsa"
	"io"
	"math/big"
	"os"
	"strings"

	"github.com/bitebait/otz/internal/netmsg"
)

const rsa1024xtea = 1

// Configuring rsa1024xtea always requires encryption; a missing, unreadable or invalid key refuses every session.
func loadRSA(path string) (*netmsg.RSA, bool) {
	file, err := os.Open(path)
	if err != nil {
		return nil, true
	}
	defer file.Close()
	data, err := io.ReadAll(file)
	if err != nil {
		return nil, true
	}
	return parseRSA(string(data)), true
}

// Validate p, q and d before using the shared CRT implementation.
func parseRSA(data string) *netmsg.RSA {
	lines := strings.SplitN(data, "\n", 4)
	if len(lines) < 3 {
		return nil
	}

	values := make([]*big.Int, 3)
	for i := range values {
		value, ok := new(big.Int).SetString(strings.Join(strings.Fields(lines[i]), ""), 10)
		if !ok || value.Sign() <= 0 || value.BitLen() > netmsg.RSABlockSize*8 {
			return nil
		}
		values[i] = value
	}
	p, q, d := values[0], values[1], values[2]
	n := new(big.Int).Mul(p, q)
	if n.BitLen() != netmsg.RSABlockSize*8 || p.Cmp(big.NewInt(1)) <= 0 || q.Cmp(big.NewInt(1)) <= 0 {
		return nil
	}
	key := &rsa.PrivateKey{
		PublicKey: rsa.PublicKey{N: n, E: 65537},
		D:         d,
		Primes:    []*big.Int{p, q},
	}
	if key.Validate() != nil {
		return nil
	}
	result, err := netmsg.NewRSA(p.String(), q.String(), d.String())
	if err != nil {
		return nil
	}
	return result
}

func (p *session) keyExchange(msg *netmsg.NetworkMessage, key *netmsg.RSA) {
	if p.state != encryptionNotSet || key == nil {
		p.reason(apMsgKeyExchangeFailed, "cannot get public key")
		return
	}
	kind := msg.GetU8()
	if kind != rsa1024xtea {
		p.reply(apMsgKeyExchangeFailed)
		p.log("no valid client key type")
		return
	}
	out := netmsg.GetOutputMessage()
	out.PutU8(apMsgKeyExchangeOK)
	out.PutU8(rsa1024xtea)
	pub := key.PublicKey()
	for _, b := range pub {
		out.PutU8(b)
	}
	p.c.Send(out)
}

func (p *session) enableEncryption(msg *netmsg.NetworkMessage, key *netmsg.RSA) {
	if p.state != encryptionNotSet || key == nil {
		p.reason(apMsgEncryptionFailed, "cannot set encryption")
		return
	}
	if msg.GetU8() != rsa1024xtea {
		p.reason(apMsgEncryptionFailed, "no valid key type")
		return
	}
	if msg.RSADecrypt(key) != nil {
		p.reason(apMsgEncryptionFailed, "wrong encrypted packet")
		return
	}

	var xtea [4]uint32
	for i := range xtea {
		xtea[i] = msg.GetU32()
	}
	p.state = notLoggedIn
	p.c.EnableXTEA(xtea)
	p.reply(apMsgEncryptionOK)
	p.log("encryption ok")
}
