// SPDX-License-Identifier: GPL-3.0-or-later

package datapack

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/tools"
)

func FuzzGameServersXML(f *testing.F) {
	f.Add(uint8(8), uint16(7172), false, false, false)
	f.Add(uint8(1), uint16(0), true, true, false)
	f.Add(uint8(12), uint16(7171), true, false, true)
	f.Fuzz(func(t *testing.T, octet uint8, port uint16, namespace, dtd, truncated bool) {
		addr := fmt.Sprintf("127.0.0.%d", octet)
		element, attribute, rootPrefix := "server", "address", ""
		if namespace {
			element, attribute, rootPrefix = "w:server", "ip", ` xmlns:w="urn:world"`
		}
		prologue, portAttribute := "", fmt.Sprintf(` port="%d"`, port)
		if dtd {
			prologue = fmt.Sprintf(`<!DOCTYPE servers [<!ATTLIST server port CDATA "%d">]>`, port)
			portAttribute = ""
		}
		source := fmt.Sprintf(`%s<servers%s><%s id="7" name="First" %s="%s"%s/>
<server id="7" name="Duplicate"/><server name="Missing ID"/></servers>`, prologue, rootPrefix, element, attribute, addr, portAttribute)
		if truncated {
			source = strings.TrimSuffix(source, "</servers>")
		}
		path := filepath.Join(t.TempDir(), "servers.xml")
		fuzzDatapackWrite(t, path, source)
		catalog, warnings, err := LoadGameServers(path)
		if truncated {
			var diag *tools.XMLError
			if catalog != nil || !errors.As(err, &diag) || diag.Path != path || diag.Line < 1 {
				t.Fatalf("unexpected server XML diagnostic: %v", err)
			}
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		got, ok := catalog.Lookup(7)
		if !ok || catalog.Len() != 1 || got.Name != "First" || got.Address != addr ||
			got.IPv4 != ([4]byte{127, 0, 0, octet}) || got.Port != uint32(port) || len(warnings) < 2 {
			t.Fatalf("wrong first server or warnings: %+v, %v", got, warnings)
		}
	})
}
