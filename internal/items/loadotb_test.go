// SPDX-License-Identifier: GPL-3.0-or-later

package items

import (
	"errors"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/otb"
)

func FuzzItemCatalogOTB(f *testing.F) {
	f.Add(uint32(3), uint32(20), uint8(0), uint16(5000), uint8(0), uint8(0))
	f.Add(^uint32(0), uint32(3), uint8(0), uint16(5000), uint8(1), uint8(0))
	f.Add(uint32(3), uint32(19), uint8(0), uint16(5000), uint8(0), uint8(0))
	f.Add(uint32(3), uint32(20), uint8(0), uint16(5000), uint8(1), uint8(1))
	f.Fuzz(func(t *testing.T, major, minor uint32, group uint8, client uint16, optional, truncate uint8) {
		data := otbFile(major, minor, [][3]uint16{{uint16(group), 100, client}})
		if optional%2 != 0 {
			data = append(data[:len(data)-2], attrSpeed, 2, 0, 42, 0, otb.NodeEnd, otb.NodeEnd)
		}
		data = data[:len(data)-int(truncate)%8]
		dir := t.TempDir()
		path := writeFile(t, dir, "items.otb", data)
		xml := writeItemXMLWithDefaults(t, dir, minimalXML)

		var acceptedWithSkip bool
		for _, skip := range []bool{true, false} {
			catalog, warnings, err := Load(path, xml, Options{SkipItemsVersion: skip})
			if err != nil {
				var outer *FormatError
				var syntax *otb.Error
				switch {
				case errors.As(err, &outer):
					if outer.Path != path || outer.Reason == "" || outer.Offset >= len(data) {
						t.Fatalf("invalid item diagnostic: %v", err)
					}
				case errors.As(err, &syntax):
					if syntax.Path != path || syntax.Offset > int64(len(data)) {
						t.Fatalf("invalid OTB diagnostic: %v", err)
					}
				default:
					t.Fatalf("expected a format diagnostic, got %v", err)
				}
				if acceptedWithSkip && (major != 3 || minor == ClientVersion860) {
					t.Fatalf("version flag unexpectedly changed acceptance: %v", err)
				}
				continue
			}
			if !skip && major == 3 && minor != ClientVersion860 {
				t.Fatal("client version mismatch was accepted")
			}
			acceptedWithSkip = acceptedWithSkip || skip
			item := catalog.Get(100)
			if catalog.Version() != (Version{Major: major, Minor: minor, Build: 1}) ||
				item.ID != 100 || item.Name != "thing" || item.ClientID != client {
				t.Fatalf("wrong version or item: %+v, item %d/%d %q", catalog.Version(), item.ID, item.ClientID, item.Name)
			}
			if client != 0 && catalog.ByClientID(int32(client)) != item {
				t.Fatalf("item 100 is missing from client ID %d", client)
			}
			if optional%2 != 0 && item.Speed != 42 {
				t.Fatalf("speed = %d, want 42", item.Speed)
			}
			if major == ^uint32(0) && (len(warnings) == 0 || !strings.Contains(warnings[0].Msg, "generic client version")) {
				t.Fatalf("missing generic version warning: %v", warnings)
			}
		}
	})
}
