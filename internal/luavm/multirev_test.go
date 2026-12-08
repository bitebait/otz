// SPDX-License-Identifier: GPL-3.0-or-later

package luavm

import (
	"testing"

	lua "github.com/yuin/gopher-lua"
)

func TestMultiRevNativeLibrary(t *testing.T) {
	L := lua.NewState()
	defer L.Close()
	key := ""
	L.SetFuncs(L.G.Global, map[string]lua.LGFunction{
		"isInArray": IsInArray,
		"vahash":    VAHash(func() string { return key }),
		"checkName": CheckName,
	})
	if err := L.DoString(`
		assert(isInArray({[99999] = "Tibia"}, "tibia"))
		assert(isInArray({enabled = false}, false))
		assert(isInArray("Tibia", "tibia") and not isInArray("Tibia", "tibia", true))
		assert(isInArray({"CAFÉ"}, "café") == false)
		assert(isInArray({"CAFé"}, "café"))
		assert(isInArray(10.25, 10.25) and not isInArray({10.25}, "10.25"))
		assert(not isInArray({{}, "tibia"}, "tibia"))
		assert(isInArray({"tibia", {}}, "tibia"))
		assert(not isInArray({}, nil) and not isInArray(false, {}))
		assert(vahash("Tibia", true) == "OHFdTtFEjzix5MZYN1matmI4pHzdAT1Eg5KF0F/YddrccOYb5I088DbqCQ1sMfSV/jFLTVAlvJrjICPhfjjOsA==")
		assert(vahash("Tibia") == "ohfdttfejzix5mzyn1matmi4phzdat1eg5kf0f/yddrccoyb5i088dbqcq1smfsv/jfltvalvjrjicphfjjosa==")
		assert(checkName("Ab Cd") and checkName("ab Cd", false) and checkName("Ab'cd-ef"))
		assert(not checkName("") and not checkName("ab Cd") and not checkName("A-b"))
		assert(not checkName("Name ") and not checkName("Baaaa") and not checkName("Ab C-D"))
	`); err != nil {
		t.Fatal(err)
	}
	key = "local-key"
	if err := L.DoString(`assert(vahash("Tibia", true) == "JTFbJW+nVkXnEuqId0f9+IudFNf6CFBPU0yeMLC2b6qqNRXrSbvVMtjDY+GzB31jukozvTTWf8GV3ULlzg2KIg==")`); err != nil {
		t.Fatal(err)
	}
}
