// SPDX-License-Identifier: GPL-3.0-or-later

package protogame

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/world"
)

type outfitChangeRecorder struct {
	GameCommands
	outfits []enums.Outfit
}

func (r *outfitChangeRecorder) PlayerChangeOutfit(_ uint32, outfit enums.Outfit) {
	r.outfits = append(r.outfits, outfit)
}

func TestEnforceOutfitColorMaxOptIn(t *testing.T) {
	boundary := enums.Outfit{LookType: 128, LookHead: 132, LookBody: 132, LookLegs: 132, LookFeet: 132, LookAddons: 1}
	aboveMax := []enums.Outfit{boundary, boundary, boundary, boundary}
	aboveMax[0].LookHead = 133
	aboveMax[1].LookBody = 133
	aboveMax[2].LookLegs = 133
	aboveMax[3].LookFeet = 133

	lookAndAddons := enums.Outfit{LookType: boundary.LookType, LookAddons: boundary.LookAddons}
	for _, tc := range []struct {
		name   string
		optIn  bool
		colors bool
		want   []enums.Outfit
	}{
		{name: "legacy", colors: true, want: append(aboveMax, boundary)},
		{name: "validate colors", optIn: true, colors: true, want: []enums.Outfit{boundary}},
		{name: "ignore colors", optIn: true, want: slices.Repeat([]enums.Outfit{lookAndAddons}, len(aboveMax)+1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.lua")
			body := fmt.Sprintf("allowChangeOutfit = true; allowChangeColors = %t; allowChangeAddons = true; enforceOutfitColorMax = %t", tc.colors, tc.optIn)
			if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			cfg, err := config.Load(path)
			if err != nil {
				t.Fatal(err)
			}
			cmds := &outfitChangeRecorder{}
			s := Session{d: &Deps{Config: config.NewHolder(cfg), Cmds: cmds}, player: &world.Player{}}

			for _, outfit := range aboveMax {
				s.outfitTask(1, false, outfit)()
			}
			s.outfitTask(1, false, boundary)()

			if !slices.Equal(cmds.outfits, tc.want) {
				t.Fatalf("outfit changes = %+v, want %+v", cmds.outfits, tc.want)
			}
		})
	}
}
