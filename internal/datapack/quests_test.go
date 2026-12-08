// SPDX-License-Identifier: GPL-3.0-or-later

package datapack

import (
	"fmt"
	"testing"
)

func FuzzQuestsXML(f *testing.F) {
	f.Add(uint16(7), uint16(1), true, false)
	f.Add(uint16(0), uint16(0), false, true)
	f.Fuzz(func(t *testing.T, id, state uint16, modsLoaded, repeatID bool) {
		prior, _ := (*Quests)(nil).WithModQuest(fuzzDatapackNode(t, `<quest id="1" name="Prior"/>`), false)
		secondID := ""
		wantSecond := max(id, 2) + 1
		if repeatID {
			secondID, wantSecond = fmt.Sprintf(` id="%d"`, id), id
			if id == 65535 {
				wantSecond = 0
			}
		}
		source := fmt.Sprintf(`<quests><quest id="%d" name="Quest">
<mission name="First"><missionstate id="%d" description="Found"/></mission>
<mission name="Second" state="Complete"/></quest><quest%s name="Additional"/></quests>`, id, state, secondID)
		old, _, err := fuzzChannelsXMLLoader(source).LoadQuestsWithMods("quests.xml", prior)
		if err != nil || old.Len() != 3 || prior.Len() != 1 {
			t.Fatalf("unexpected quest merge: %v", err)
		}
		quests := old.All()
		q := quests[1]
		if quests[0] != prior.All()[0] || q.ID != id || quests[2].ID != wantSecond ||
			len(q.Missions) != 2 || q.Missions[0].Name != "First" || q.Missions[0].States[uint32(state)] != "Found" ||
			q.Missions[1].Name != "Second" || q.Missions[1].State != "Complete" {
			t.Fatalf("wrong ordered quests and missions: %+v, %+v", q, quests[2])
		}
		next, _ := old.WithModQuest(fuzzDatapackNode(t, `<quest name="Quest"/>`), modsLoaded)
		if next.Len() != 4-fuzzBoolCount(modsLoaded) || old.Len() != 3 || old.All()[1] != q {
			t.Fatal("mod quest did not retain the original catalog")
		}
	})
}
