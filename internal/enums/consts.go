// SPDX-License-Identifier: GPL-3.0-or-later

package enums

import "strings"

const (
	ClientVersionMin    = 860
	ClientVersionMax    = 860
	ClientVersionString = "Only clients with protocol 8.6 allowed!"

	// SoftwareName is the engine name in status replies and the software command.
	SoftwareName     = "OTZ"
	SoftwareProtocol = "8.6"
	// VersionDatabase is VERSION_DATABASE. The r3777 schemas use 25 for MySQL
	// and 26 for SQLite (see MATRIX.md). The persistence layer selects the version.
	VersionDatabase = 25
)

// SoftwareVersion is the engine version in status replies and the software command.
// Release builds replace the default with -ldflags -X.
var SoftwareVersion = "dev"

// Version returns the engine version without the Git tag prefix.
func Version() string { return strings.TrimPrefix(SoftwareVersion, "v") }

// Reserved player-storage key ranges.
const (
	PSTRG_RESERVED_RANGE_START = 10000000
	PSTRG_RESERVED_RANGE_SIZE  = 10000000

	PSTRG_OUTFITS_RANGE_START = PSTRG_RESERVED_RANGE_START + 1000
	PSTRG_OUTFITS_RANGE_SIZE  = 500

	PSTRG_OUTFITSID_RANGE_START = PSTRG_RESERVED_RANGE_START + 1500
	PSTRG_OUTFITSID_RANGE_SIZE  = 500
)

// IsInKeyRange ports IS_IN_KEYRANGE(key, range): key >= start && key-start < size.
// Subtraction uses int32, matching the C++ callers' key type.
func IsInKeyRange(key, start, size int32) bool {
	return key >= start && (key-start) < size
}

// Networking sizes and ban flags.
const (
	NETWORK_CRYPTOHEADER_SIZE = 8
	NETWORK_RETRY_TIMEOUT     = 5000
	NETWORK_DEFAULT_SIZE      = 4096
	NETWORK_HEADER_SIZE       = 2
	NETWORK_MAX_SIZE          = 15360

	IPBAN_FLAG = 128
	LOCALHOST  = 2130706433
)

// reverseFluidMap maps a client fluid code to a server fluid. It is read-only.
var reverseFluidMap = [...]uint8{
	uint8(FLUID_EMPTY),
	uint8(FLUID_WATER),
	uint8(FLUID_MANA),
	uint8(FLUID_BEER),
	uint8(FLUID_EMPTY),
	uint8(FLUID_BLOOD),
	uint8(FLUID_SLIME),
	uint8(FLUID_EMPTY),
	uint8(FLUID_LEMONADE),
	uint8(FLUID_MILK),
}

// fluidMap maps a server fluid to an 8.60 client fluid code.
var fluidMap = [...]uint8{
	uint8(CLIENTFLUID_EMPTY),
	uint8(CLIENTFLUID_BLUE),
	uint8(CLIENTFLUID_RED),
	uint8(CLIENTFLUID_BROWN_1),
	uint8(CLIENTFLUID_GREEN),
	uint8(CLIENTFLUID_YELLOW),
	uint8(CLIENTFLUID_WHITE),
	uint8(CLIENTFLUID_PURPLE),
}

// ClientFluid returns the 8.60 client fluid code from fluidMap[fluid%8].
func ClientFluid(fluid uint32) uint8 { return fluidMap[fluid%8] }

// ServerFluid maps a client fluid code to a server fluid. It returns false when the code is outside the table.
// It returns false outside the 10-entry table, mirroring the C++ callers' bounds checks.
func ServerFluid(index int) (fluid uint8, ok bool) {
	if index < 0 || index >= len(reverseFluidMap) {
		return 0, false
	}
	return reverseFluidMap[index], true
}

// ReverseFluidMapLen is sizeof(reverseFluidMap)/sizeof(int8_t) in C++.
const ReverseFluidMapLen = 10
