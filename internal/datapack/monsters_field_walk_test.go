// SPDX-License-Identifier: GPL-3.0-or-later

package datapack

import "testing"

func TestMonsterType_WalksOnEnergyFireAndPoisonUnlessXMLSaysNo(t *testing.T) {
	loaded, warnings := monOne(t, ``, `<health now="1" max="1"/>`)
	if len(warnings) != 0 {
		t.Fatalf("warnings: %v", warnings)
	}
	if !loaded.CanWalkOnEnergy || !loaded.CanWalkOnFire || !loaded.CanWalkOnPoison {
		t.Fatalf("loaded defaults energy=%v fire=%v poison=%v", loaded.CanWalkOnEnergy, loaded.CanWalkOnFire, loaded.CanWalkOnPoison)
	}
	loaded, warnings = monOne(t, ``, `<health now="1" max="1"/><flags><flag canwalkonenergy="0" canwalkonfire="false" canwalkonpoison="1"/></flags>`)
	if len(warnings) != 0 {
		t.Fatalf("warnings: %v", warnings)
	}
	if loaded.CanWalkOnEnergy || loaded.CanWalkOnFire || !loaded.CanWalkOnPoison {
		t.Fatalf("xml override energy=%v fire=%v poison=%v", loaded.CanWalkOnEnergy, loaded.CanWalkOnFire, loaded.CanWalkOnPoison)
	}
}
