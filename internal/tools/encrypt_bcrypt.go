// SPDX-License-Identifier: GPL-3.0-or-later

package tools

import (
	"encoding/base64"
	"errors"
	"strconv"
	"strings"

	"golang.org/x/crypto/bcrypt"
)

// BcryptHashSize is the byte length of an encoded bcrypt hash.
const BcryptHashSize = 60

var bcryptBase64 = base64.NewEncoding("./ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789").WithPadding(base64.NoPadding).Strict()

// BcryptPasswordValid checks the bcrypt byte limit and rejects embedded NUL bytes.
func BcryptPasswordValid(password string) bool {
	return len(password) <= 72 && strings.IndexByte(password, 0) < 0
}

// HashBcrypt validates the password and creates a bcrypt hash with cost 12.
func HashBcrypt(password string) (string, error) {
	if !BcryptPasswordValid(password) {
		return "", errors.New("bcrypt password must be at most 72 bytes and cannot contain NUL")
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), 12)
	return string(hash), err
}

// CheckBcrypt checks the encoding and cost before verifying the password.
func CheckBcrypt(password, hash string) bool {
	if !BcryptPasswordValid(password) || len(hash) != BcryptHashSize ||
		!strings.HasPrefix(hash, "$2") || !strings.ContainsRune("aby", rune(hash[2])) ||
		hash[3] != '$' || hash[6] != '$' {
		return false
	}
	if hash[4] < '0' || hash[4] > '9' || hash[5] < '0' || hash[5] > '9' {
		return false
	}
	cost, _ := strconv.Atoi(hash[4:6])
	if cost < bcrypt.MinCost || cost > 14 {
		return false
	}
	var decoded [23]byte
	if n, err := bcryptBase64.Decode(decoded[:], []byte(hash[7:29])); err != nil || n != 16 {
		return false
	}
	if n, err := bcryptBase64.Decode(decoded[:], []byte(hash[29:])); err != nil || n != 23 {
		return false
	}
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil
}
