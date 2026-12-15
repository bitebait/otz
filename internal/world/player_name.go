// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"strings"
	"unicode/utf8"

	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/tools"
)

func (g *Game) resolveOnlineName(name string, source tools.NameSource, eligible func(*Player) bool) (*Player, tools.NameStatus) {
	if name == "" {
		return nil, tools.NameAbsent
	}
	if source <= tools.NameSourceInternal && isASCIIName(name) {
		p, unique := g.uniqueOnlineASCIIName(name, eligible)
		if unique {
			if p == nil {
				return nil, tools.NameAbsent
			}
			return p, tools.NameFound
		}
	}
	alternative, hasAlternative := alternatePlayerName(name, source)
	var candidates []tools.NameCandidate
	for i, p := range g.playerOrder {
		if p.IsRemoved() || eligible != nil && !eligible(p) {
			continue
		}
		if source == tools.NameSourceLatin1 {
			wire, ok := tools.CandidateSelector(source, p.name)
			if !ok || !equalFoldASCII(wire, name) {
				continue
			}
		} else if !equalFoldASCII(p.name, name) && (!hasAlternative || !equalFoldASCII(p.name, alternative)) {
			continue
		}
		if p.guid != 0 {
			duplicate := false
			for _, candidate := range candidates {
				if g.playerOrder[candidate.GUID-1].guid == p.guid {
					duplicate = true
					break
				}
			}
			if duplicate {
				continue
			}
		}
		candidates = append(candidates, tools.NameCandidate{GUID: uint32(i + 1), Name: p.name})
	}
	hit, status, err := tools.ResolveName(source, name, candidates)
	if err != nil || status != tools.NameFound {
		return nil, status
	}
	return g.playerOrder[hit.GUID-1], status
}

func isASCIIName(name string) bool {
	for i := 0; i < len(name); i++ {
		if name[i] == 0 || name[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

func (g *Game) uniqueOnlineASCIIName(name string, eligible func(*Player) bool) (*Player, bool) {
	var match *Player
	for _, p := range g.playerOrder {
		if p.IsRemoved() || !equalFoldASCII(p.name, name) || eligible != nil && !eligible(p) {
			continue
		}
		if match == nil {
			match = p
		} else if match.guid == 0 || match.guid != p.guid {
			return nil, false
		}
	}
	return match, true
}

func (g *Game) resolveOnlinePrefix(prefix string, source tools.NameSource) (*Player, tools.NameStatus) {
	if _, status, err := tools.ResolveName(source, prefix, nil); err != nil {
		return nil, status
	}
	alt, hasAlt := alternatePlayerName(prefix, source)
	var matches [2]*Player
	var ambiguous [2]bool
	for _, p := range g.playerOrder {
		if p.IsRemoved() || strings.IndexByte(p.name, 0) >= 0 {
			continue
		}
		name := p.name
		if source == tools.NameSourceLatin1 {
			var ok bool
			name, ok = tools.CandidateSelector(source, name)
			if !ok {
				continue
			}
		}
		rank := -1
		switch {
		case hasASCIIPrefix(name, prefix):
			rank = 0
		case source != tools.NameSourceLatin1 && hasAlt && hasASCIIPrefix(name, alt):
			rank = 1
		}
		if rank < 0 {
			continue
		}
		if first := matches[rank]; first == nil {
			matches[rank] = p
		} else if first.guid == 0 || p.guid != first.guid {
			ambiguous[rank] = true
		}
	}
	for i, p := range matches {
		if ambiguous[i] {
			return nil, tools.NameAmbiguous
		}
		if p != nil {
			return p, tools.NameFound
		}
	}
	return nil, tools.NameAbsent
}

func hasASCIIPrefix(name, prefix string) bool {
	return len(name) >= len(prefix) && equalFoldASCII(name[:len(prefix)], prefix)
}

func alternatePlayerName(name string, source tools.NameSource) (string, bool) {
	if isASCIIName(name) {
		return "", false
	}
	if source == tools.NameSourceLatin1 || !utf8.ValidString(name) {
		return tools.ExpandClientName(name)
	}
	return tools.ProjectClientName(name)
}

// resolveExactOnlinePlayer returns the live character whose stored name is
// exactly name. A non-ASCII Latin-1 selector can match a second spelling, so
// that lookup stays with the directory. An account manager and a character
// without a persistent id are not stored identities.
func (g *Game) resolveExactOnlinePlayer(name string, source tools.NameSource) (*Player, bool) {
	if source == tools.NameSourceLatin1 && !isASCIIName(name) {
		return nil, false
	}
	target, status := g.resolveOnlineName(name, source, nil)
	if status != tools.NameFound || target.IsAccountManager() || target.guid == 0 || target.name != name {
		return nil, false
	}
	return target, true
}

// resolvePrivateChannelName resolves the character selected for a private
// conversation. An exact live spelling does not read the directory.
func (g *Game) resolvePrivateChannelName(name string, source tools.NameSource) (persist.PlayerNameIdentity, tools.NameStatus, error) {
	if target, found := g.resolveExactOnlinePlayer(name, source); found {
		return persist.PlayerNameIdentity{NameHit: tools.NameHit{Canonical: target.name}}, tools.NameFound, nil
	}
	return g.resolveDirectoryName(name, source, false)
}

func (g *Game) resolveDirectoryName(name string, source tools.NameSource, multiworld bool) (persist.PlayerNameIdentity, tools.NameStatus, error) {
	if resolver, ok := g.Directory.(persist.PlayerNameResolver); ok {
		return resolver.ResolvePlayerName(name, source, multiworld)
	}
	if g.Directory != nil {
		if guid, canonical, ok := g.Directory.GetGUIDByName(name, multiworld); ok {
			return persist.PlayerNameIdentity{NameHit: tools.NameHit{GUID: guid, Canonical: canonical}}, tools.NameFound, nil
		}
	}
	return persist.PlayerNameIdentity{}, tools.NameAbsent, nil
}
