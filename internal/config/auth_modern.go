// SPDX-License-Identifier: GPL-3.0-or-later

package config

import "strings"

// AuthModern controls bcrypt verification and migration from the configured legacy hash.
type AuthModern struct {
	Bcrypt         bool
	LegacyType     string
	UpgradeOnLogin bool
}

// AuthModern derives the password policy from the selected encryption type and migration settings.
func (c *Config) AuthModern() AuthModern {
	return AuthModern{
		Bcrypt:         strings.EqualFold(c.String(EncryptionType), "bcrypt"),
		LegacyType:     c.String(BcryptLegacyType),
		UpgradeOnLogin: c.Bool(BcryptUpgradeOnLogin),
	}
}
