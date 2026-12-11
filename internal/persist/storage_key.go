// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// StorageKey identifies numeric storage by its canonical decimal spelling.
type StorageKey string

// StorageEntry pairs a key with its value.
type StorageEntry struct {
	Key   StorageKey
	Value string
}

// NumericStorageKey returns the canonical decimal spelling of a numeric key.
func NumericStorageKey(key uint32) StorageKey {
	return StorageKey(strconv.FormatUint(uint64(key), 10))
}

// Uint32 returns the number if the key is a canonical uint32 decimal.
func (key StorageKey) Uint32() (uint32, bool) {
	if key == "" || len(key) > 10 || len(key) > 1 && key[0] == '0' {
		return 0, false
	}
	n, err := strconv.ParseUint(string(key), 10, 32)
	if err != nil {
		return 0, false
	}
	return uint32(n), true
}

// Valid reports whether the key fits the storage domain shared by scripts and SQL.
func (key StorageKey) Valid() bool {
	text := string(key)
	return text != "" && len(text) <= 32*utf8.UTFMax && !strings.ContainsRune(text, 0) &&
		utf8.ValidString(text) && utf8.RuneCountInString(text) <= 32
}

func storageEntries(values map[StorageKey]string) []StorageEntry {
	return storageEntriesInto(nil, values)
}

func storageEntriesInto(buffer []StorageEntry, values map[StorageKey]string) []StorageEntry {
	entries := slices.Grow(buffer[:0], len(values))
	for key, value := range values {
		entries = append(entries, StorageEntry{Key: key, Value: value})
	}
	sortStorageEntries(entries)
	return entries
}

// Compare orders numeric keys by value, then literal keys by bytes.
func (key StorageKey) Compare(other StorageKey) int {
	a, aNumeric := key.Uint32()
	b, bNumeric := other.Uint32()
	switch {
	case aNumeric && bNumeric:
		return cmp.Compare(a, b)
	case aNumeric:
		return -1
	case bNumeric:
		return 1
	default:
		return cmp.Compare(key, other)
	}
}

func sortStorageEntries(entries []StorageEntry) {
	slices.SortFunc(entries, func(a, b StorageEntry) int { return a.Key.Compare(b.Key) })
}
