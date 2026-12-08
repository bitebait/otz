// SPDX-License-Identifier: GPL-3.0-or-later

package datapack

import (
	"sync"

	"github.com/bitebait/otz/internal/tools"
)

// Mission defines a quest objective and the descriptions selected by its recorded progress.
type Mission struct {
	Name, State string
	StorageID   uint32
	StartValue  int32
	EndValue    int32
	States      map[uint32]string

	stateMu  sync.Mutex
	maxState uint32
}

// Description selects a description for the recorded progress and expands its state placeholder.
func (m *Mission) Description(value string) string {
	replace := func(s string) string {
		out, _ := tools.ReplaceString(s, "|STATE|", value)
		return out
	}
	if len(m.State) > 0 {
		return replace(m.State)
	}
	cur := tools.Atoi(value)
	m.stateMu.Lock()
	defer m.stateMu.Unlock()
	if cur >= m.EndValue {
		return replace(m.States[m.maxState])
	}
	if cur >= m.StartValue {
		id := uint32(cur - m.StartValue)

		m.maxState = max(m.maxState, id)
		return replace(m.States[id])
	}
	return "Couldn't retrieve any mission description, please report to a gamemaster."
}

// DisplayName adds the completion marker to the mission name when appropriate.
func (m *Mission) DisplayName(completed bool) string {
	if completed {
		return m.Name + " (completed)"
	}
	return m.Name
}

// Quest describes journal visibility and the ordered objectives for a quest.
type Quest struct {
	Name         string
	ID           uint16
	StorageID    uint32
	StorageValue int32
	Missions     []*Mission
}

// Quests holds the loaded journal definitions and their ID allocation state.
type Quests struct {
	list   []*Quest
	lastID uint16
	hasID  bool
}

// LastID returns the last assigned ID, using one as the initial value.
func (q *Quests) LastID() uint16 {
	if q == nil || !q.hasID {
		return 1
	}
	return q.lastID
}

// Len counts the loaded quests.
func (q *Quests) Len() int { return len(q.list) }

// All returns a copy of the quests in journal order.
func (q *Quests) All() []*Quest { return append([]*Quest(nil), q.list...) }

// ByID looks up the quest with the given journal ID.
func (q *Quests) ByID(id uint16) (*Quest, bool) {
	for _, x := range q.list {
		if x.ID == id {
			return x, true
		}
	}
	return nil, false
}

// LoadQuests reads the base journal definitions without prior mod quests.
func LoadQuests(path string) (*Quests, []Warning, error) { return loadQuests(path, nil) }

// LoadQuestsWithMods appends quests.xml to the mod quests loaded before INIT.
func LoadQuestsWithMods(path string, modQuests *Quests) (*Quests, []Warning, error) {
	return XMLLoader(nil).LoadQuestsWithMods(path, modQuests)
}

// LoadQuestsWithMods reads the base journal with the supplied XML loader and retains prior mod quests.
func (load XMLLoader) LoadQuestsWithMods(path string, modQuests *Quests) (*Quests, []Warning, error) {
	return load.loadQuests(path, modQuests)
}

// ReloadQuests reads new definitions while continuing ID allocation from the previous snapshot.
func ReloadQuests(path string, prev *Quests) (*Quests, []Warning, error) {
	return loadQuests(path, &Quests{lastID: prev.LastID(), hasID: true})
}

func loadQuests(path string, prior *Quests) (*Quests, []Warning, error) {
	return XMLLoader(nil).loadQuests(path, prior)
}

func (load XMLLoader) loadQuests(path string, prior *Quests) (*Quests, []Warning, error) {
	w := warner{xml: load}
	root, err := w.openDoc(path,
		"[Warning - Quests::loadFromXml] Cannot load quests file.",
		"[Error - Quests::loadFromXml] Malformed quests file.", "quests")
	if err != nil {
		return prior, w.list, err
	}
	last := prior.LastID()
	out := &Quests{hasID: true}
	if prior != nil {
		out.list = prior.All()
	}
	for _, p := range root.Children {
		if q := parseQuestNode(p, &w, &last); q != nil {
			out.list = append(out.list, q)
		}
	}
	out.lastID = last
	return out, w.list, nil
}

func parseQuestNode(p *tools.XMLNode, w *warner, lastID *uint16) *Quest {
	if p.Name != "quest" {
		return nil
	}
	id := uint32(*lastID)
	if v, ok := p.ReadInteger("id"); ok && id > 0 {
		id = uint32(v)
		if id > uint32(*lastID) {
			*lastID = uint16(id)
		}
	}
	var name string
	if s, ok := p.ReadString("name"); ok {
		name = s
	}
	var startStorageID uint32
	if v, ok := vocIntAlt(p, "startstorageid", "storageId"); ok {
		startStorageID = uint32(v)
	}
	var startStorageValue int32
	if v, ok := vocIntAlt(p, "startstoragevalue", "storageValue"); ok {
		startStorageValue = v
	}
	quest := &Quest{Name: name, ID: uint16(id), StorageID: startStorageID, StorageValue: startStorageValue}

	for _, mn := range p.Children {
		if mn.Name != "mission" {
			continue
		}
		var mname, mstate string
		if s, ok := mn.ReadString("name"); ok {
			mname = s
		}
		if s, ok := mn.ReadString("state"); ok {
			mstate = s
		} else if s, ok := mn.ReadString("description"); ok {
			mstate = s
		}
		var storageID uint32
		if v, ok := vocIntAlt(mn, "storageid", "storageId"); ok {
			storageID = uint32(v)
		}
		var startValue, endValue int32
		if v, ok := vocIntAlt(mn, "startvalue", "startValue"); ok {
			startValue = v
		}
		if v, ok := vocIntAlt(mn, "endvalue", "endValue"); ok {
			endValue = v
		}
		m := &Mission{Name: mname, State: mstate, StorageID: storageID, StartValue: startValue, EndValue: endValue, States: map[uint32]string{}}
		if mstate == "" {
			for _, sn := range mn.Children {
				if sn.Name != "missionstate" {
					continue
				}
				sid, ok := sn.ReadInteger("id")
				if !ok {
					w.warn("[Warning - Quests::parseQuestNode] Missing missionId for mission state")
					continue
				}
				var desc string
				if s, ok := sn.ReadString("description"); ok {
					desc = s
				}
				m.States[uint32(sid)] = desc
				m.maxState = max(m.maxState, uint32(sid))
			}
		}
		quest.Missions = append(quest.Missions, m)
	}
	*lastID++
	return quest
}
