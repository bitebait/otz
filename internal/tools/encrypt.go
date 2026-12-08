// SPDX-License-Identifier: GPL-3.0-or-later

package tools

import (
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/subtle"

	"github.com/bitebait/otz/internal/enums"
)

const (
	hexUpper = "0123456789ABCDEF"
	hexLower = "0123456789abcdef"
)

func hexDigest(md []byte, upperCase bool) string {
	digits := hexLower
	if upperCase {
		digits = hexUpper
	}
	out := make([]byte, 0, len(md)*2)
	for _, b := range md {
		out = append(out, digits[b>>4], digits[b&0x0F])
	}
	return string(out)
}

// TransformToMD5 returns the MD5 digest as hexadecimal in the requested case.
func TransformToMD5(plainText string, upperCase bool) string {
	sum := md5.Sum([]byte(plainText))
	return hexDigest(sum[:], upperCase)
}

// TransformToSHA1 returns the SHA-1 digest as hexadecimal in the requested case.
func TransformToSHA1(plainText string, upperCase bool) string {
	sum := sha1.Sum([]byte(plainText))
	return hexDigest(sum[:], upperCase)
}

// TransformToSHA256 returns the SHA-256 digest as hexadecimal in the requested case.
func TransformToSHA256(plainText string, upperCase bool) string {
	sum := sha256.Sum256([]byte(plainText))
	return hexDigest(sum[:], upperCase)
}

// TransformToSHA512 returns the SHA-512 digest as hexadecimal in the requested case.
func TransformToSHA512(plainText string, upperCase bool) string {
	sum := sha512.Sum512([]byte(plainText))
	return hexDigest(sum[:], upperCase)
}

// Encrypt applies the configured password representation and output case.
func Encrypt(str string, typ enums.Encryption, upperCase bool) string {
	switch typ {
	case enums.ENCRYPTION_MD5:
		return TransformToMD5(str, upperCase)
	case enums.ENCRYPTION_SHA1:
		return TransformToSHA1(str, upperCase)
	case enums.ENCRYPTION_SHA256:
		return TransformToSHA256(str, upperCase)
	case enums.ENCRYPTION_SHA512:
		return TransformToSHA512(str, upperCase)
	}
	if upperCase {
		return AsUpperCaseString(str)
	}
	return str
}

// EncryptTest compares a password against the configured representation without regard to case.
func EncryptTest(plain, hash string, typ enums.Encryption) bool {
	want := Encrypt(plain, typ, true)
	got := AsUpperCaseString(hash)
	return subtle.ConstantTimeCompare([]byte(want), []byte(got)) == 1
}
