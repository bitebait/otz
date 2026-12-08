// SPDX-License-Identifier: GPL-3.0-or-later

package tools_test

import (
	"testing"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/enums"
)

func TestEncryptionValuesMatchConfig(t *testing.T) {
	for _, c := range []struct {
		cfg int32
		enm enums.Encryption
	}{
		{config.EncryptionPlain, enums.ENCRYPTION_PLAIN}, {config.EncryptionMD5, enums.ENCRYPTION_MD5},
		{config.EncryptionSHA1, enums.ENCRYPTION_SHA1}, {config.EncryptionSHA256, enums.ENCRYPTION_SHA256},
		{config.EncryptionSHA512, enums.ENCRYPTION_SHA512},
	} {
		if enums.Encryption(c.cfg) != c.enm {
			t.Errorf("config %d != enums %d", c.cfg, c.enm)
		}
	}
}
