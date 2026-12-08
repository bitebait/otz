// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"fmt"
	"strings"

	lua "github.com/yuin/gopher-lua"
)

const clientEncodingKey = "clientEncoding"

// ClientEncoding selects how the 8.60 protocol handles text and names.
type ClientEncoding uint8

const (
	// ClientEncodingRaw sends outbound text byte for byte.
	ClientEncodingRaw ClientEncoding = iota
	// ClientEncodingLatin1 uses ISO-8859-1 for client text and name fields.
	ClientEncodingLatin1
)

// String returns the configuration value for the encoding.
func (e ClientEncoding) String() string {
	if e == ClientEncodingLatin1 {
		return "latin1"
	}
	return "raw"
}

// ClientEncoding returns the configured encoding, defaulting to raw.
func (c *Config) ClientEncoding() ClientEncoding {
	if c == nil {
		return ClientEncodingRaw
	}
	return c.clientEncoding
}

func readClientEncoding(g *globalReader) (ClientEncoding, error) {
	value := g.get(clientEncodingKey)
	if value == lua.LNil {
		return ClientEncodingRaw, nil
	}
	s, ok := value.(lua.LString)
	if !ok {
		return ClientEncodingRaw, fmt.Errorf("%s: expected a string", clientEncodingKey)
	}
	switch strings.ToLower(strings.TrimSpace(string(s))) {
	case "raw":
		return ClientEncodingRaw, nil
	case "latin1":
		return ClientEncodingLatin1, nil
	default:
		return ClientEncodingRaw, fmt.Errorf("%s: invalid value %q (expected \"raw\" or \"latin1\")", clientEncodingKey, string(s))
	}
}
