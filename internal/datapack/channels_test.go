// SPDX-License-Identifier: GPL-3.0-or-later

package datapack

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/tools"
)

func fuzzChannelsXMLLoader(source string) XMLLoader {
	return func(path string) (*tools.XMLDoc, error) {
		return tools.ParseXML(path, []byte(source))
	}
}

func fuzzDatapackNode(t *testing.T, source string) *tools.XMLNode {
	t.Helper()
	doc, err := fuzzChannelsXMLLoader(source).Read("mod.xml")
	if err != nil {
		t.Fatal(err)
	}
	return doc.Root
}

func FuzzChannelsXML(f *testing.F) {
	f.Add(uint16(3), int32(1), false, false)
	f.Add(uint16(9), int32(-1), true, false)
	f.Add(uint16(2), int32(0), false, true)
	f.Fuzz(func(t *testing.T, channel uint16, access int32, unknown, wrongRoot bool) {
		id := 2 + channel%1000
		vocations := &Vocations{byID: map[uint32]*Vocation{1: {ID: 1, Name: "Mage"}}, ids: []uint32{1}}
		name := "mAgE"
		if unknown {
			name = "Unknown"
		}
		source := fmt.Sprintf(`<channels><channel id="%d" name="original" access="%d"><vocation name="%s"/></channel>
<channel id="%d" name="duplicate"/></channels>`, id, access, name, id)
		if wrongRoot {
			source = strings.ReplaceAll(source, "channels", "groups")
		}
		load := fuzzChannelsXMLLoader(source)
		old, warnings, err := load.LoadChannels("channels.xml", vocations)
		if wrongRoot {
			if old != nil || err == nil || !strings.Contains(err.Error(), "channels.xml") {
				t.Fatalf("unexpected wrong root diagnostic: %v", err)
			}
			return
		}
		again, warningsAgain, errAgain := load.LoadChannels("channels.xml", vocations)
		if err != nil || errAgain != nil || !reflect.DeepEqual(old, again) || !slices.Equal(warnings, warningsAgain) {
			t.Fatalf("inconsistent channels: %v, %v", err, errAgain)
		}
		original, ok := old.Get(id)
		if !ok || old.Len() != 1 || original.Name != "original" || original.Access != uint32(access) ||
			original.Level != 1 || original.Vocations[1] == unknown || len(warnings) != 1+fuzzBoolCount(unknown) {
			t.Fatalf("wrong channel or warnings: %+v, %v", original, warnings)
		}
		node := fuzzDatapackNode(t, fmt.Sprintf(`<channel id="%d" name="changed" override="yes"/>`, id))
		next, changes, _ := old.WithModChannel(node, vocations)
		changed, changedOK := next.Get(id)
		update, updateOK := changes.Get(id)
		if !changedOK || !updateOK || changed != update || changed.Name != "changed" || original.Name != "original" {
			t.Fatal("mod did not publish a separate channel update")
		}
	})
}

func fuzzBoolCount(value bool) int {
	if value {
		return 1
	}
	return 0
}

func fuzzDatapackWrite(t *testing.T, path, source string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
}
