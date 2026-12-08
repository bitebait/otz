// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"errors"
	"iter"
	"maps"
	"strings"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/netmsg"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/tools"
)

var errHouseListName = errors.New("house access list name cannot be selected")

const houseListCooldown = 2000

type houseWindowText struct {
	source         tools.NameSource
	original, sent string
	lines          map[string][]string
}

type houseWindowProjection struct {
	raw      string
	deadline int64
	window   *houseWindowText
	err      error
}

func houseListCoolingDown(now, deadline int64) bool {
	// A deadline farther ahead than one cooldown means the clock stepped back.
	return now < deadline && deadline-now <= houseListCooldown
}

func (g *Game) houseNameSource() tools.NameSource {
	if cfg := g.cfg(); cfg != nil && cfg.ClientEncoding() == config.ClientEncodingLatin1 {
		return tools.NameSourceLatin1
	}
	return tools.NameSourceRaw
}

func validHouseWindowText(text string) bool {
	return len(text) <= netmsg.MaxStringSize && strings.IndexByte(text, 0) < 0
}

func (g *Game) openHouseList(p *Player, h *House, listID uint32) {
	raw, ok := h.AccessList(listID)
	var w *houseWindowText
	if p.client != nil && ok {
		var err error
		w, err = g.houseWindow(h, listID, raw)
		if err != nil {
			p.setEditHouse(nil, 0)
			g.refuseHouseWindow(p, h, err)
			return
		}
	}
	p.setEditHouse(h, listID)
	p.houseWindow = w
	if w != nil {
		p.client.SendHouseWindow(p.windowTextID, w.sent)
	}
	g.addMagicEffect(p.Position(), uint8(enums.MAGIC_EFFECT_WRAPS_BLUE))
}

func (g *Game) houseWindow(h *House, listID uint32, raw string) (*houseWindowText, error) {
	if !validHouseWindowText(raw) {
		return nil, errHouseListName
	}
	source := g.houseNameSource()
	if source != tools.NameSourceLatin1 {
		return g.prepareHouseWindow(raw, source)
	}
	now := g.now()
	if cached, ok := h.windowProjections[listID]; ok && cached.raw == raw && houseListCoolingDown(now, cached.deadline) {
		return cached.window, cached.err
	}
	w, err := g.prepareHouseWindow(raw, source)
	if h.windowProjections == nil {
		h.windowProjections = make(map[uint32]houseWindowProjection)
	}
	h.windowProjections[listID] = houseWindowProjection{raw: raw, deadline: now + houseListCooldown, window: w, err: err}
	return w, err
}

func (g *Game) prepareHouseWindow(raw string, source tools.NameSource) (*houseWindowText, error) {
	w := houseWindowText{source: source, original: raw}
	var projected map[string]string
	if w.source == tools.NameSourceLatin1 {
		var err error
		projected, err = g.projectHouseListNames(raw)
		if err != nil {
			return nil, err
		}
	}
	w.lines = make(map[string][]string)
	sent, err := transformHouseWindow(raw, func(line, token string, start int) (string, error) {
		sent := line
		if wire, ok := projected[token]; ok {
			sent = replaceHouseListName(line, token, start, wire)
		}
		w.lines[sent] = append(w.lines[sent], line)
		return sent, nil
	})
	if err != nil {
		return nil, err
	}
	if !validHouseWindowText(sent) {
		return nil, errHouseListName
	}
	w.sent = sent
	return &w, nil
}

func (g *Game) projectHouseListNames(raw string) (map[string]string, error) {
	var tokens []string
	for _, token := range houseWindowLines(raw) {
		if token != "" {
			tokens = append(tokens, token)
		}
	}
	if len(tokens) == 0 || g.Directory == nil {
		return nil, nil
	}
	resolver, ok := g.Directory.(persist.PlayerNameBatchResolver)
	if !ok {
		return nil, errors.New("house name batch resolver is unavailable")
	}
	matches, err := resolver.ResolvePlayerNames(tokens, tools.NameSourceInternal, false)
	if err != nil {
		return nil, err
	}
	projected := make(map[string]string)
	var selectors []string
	for _, token := range tokens {
		hit := matches[token]
		if hit.Status == tools.NameAbsent {
			continue
		}
		if hit.Status != tools.NameFound {
			return nil, errHouseListName
		}
		wire, ok := tools.CandidateSelector(tools.NameSourceLatin1, hit.Canonical)
		if !ok || !houseListNameFits(wire) {
			return nil, errHouseListName
		}
		if original, ok := tools.CandidateSelector(tools.NameSourceLatin1, token); ok && equalFoldASCII(original, wire) {
			wire = original
		}
		if isASCIIName(wire) && wire == hit.Canonical {
			continue
		}
		projected[token] = wire
		selectors = append(selectors, wire)
	}
	if len(selectors) == 0 {
		return nil, nil
	}
	selected, err := resolver.ResolvePlayerNames(selectors, tools.NameSourceLatin1, false)
	if err != nil {
		return nil, err
	}
	for token, wire := range projected {
		if hit := selected[wire]; hit.Status != tools.NameFound || hit.GUID != matches[token].GUID {
			return nil, errHouseListName
		}
	}
	return projected, nil
}

func replaceHouseListName(line, token string, start int, replacement string) string {
	if token == replacement {
		return line
	}
	return line[:start] + replacement + line[start+len(token):]
}

func houseListNameFits(name string) bool {
	return houseListToken(name) == name && name != "" && !strings.ContainsAny(name, "@!*?\n")
}

func houseWindowLines(raw string) iter.Seq2[string, string] {
	return func(yield func(line, token string) bool) {
		entries := 0
		for line := range strings.SplitAfterSeq(raw, "\n") {
			token := houseListToken(strings.TrimSuffix(line, "\n"))
			if token != "" {
				entries++
				if entries > accessListMaxEntries || strings.ContainsAny(token, "@!*?") {
					token = ""
				}
			}
			if !yield(line, token) {
				return
			}
		}
	}
}

func transformHouseWindow(raw string, change func(line, token string, start int) (string, error)) (string, error) {
	var out strings.Builder
	out.Grow(len(raw))
	for line, token := range houseWindowLines(raw) {
		next, err := change(line, token, strings.Index(line, token))
		if err != nil {
			return "", err
		}
		out.WriteString(next)
	}
	return out.String(), nil
}

func (g *Game) resolveHouseWindow(w *houseWindowText, incoming string) (string, HouseLookup, error) {
	names := make(map[string]tools.NameHit)
	lines := maps.Clone(w.lines)
	text, err := transformHouseWindow(incoming, func(line, token string, start int) (string, error) {
		source := w.source
		if originals := lines[line]; len(originals) != 0 {
			lines[line] = originals[1:]
			original := originals[0]
			if token != "" {
				token = houseListToken(strings.TrimSuffix(original, "\n"))
			}
			line, source = original, tools.NameSourceInternal
		}
		if token == "" {
			return line, nil
		}
		hit, status, err := g.resolveDirectoryName(token, source, false)
		if err != nil {
			return "", err
		}
		if status == tools.NameAbsent || status == tools.NameAmbiguous && source == tools.NameSourceInternal {
			return line, nil
		}
		if status != tools.NameFound {
			return "", errHouseListName
		}
		if source != tools.NameSourceInternal {
			if !houseListNameFits(hit.Canonical) {
				return "", errHouseListName
			}
			line = replaceHouseListName(line, token, start, hit.Canonical)
			token = hit.Canonical
		}
		names[token] = hit.NameHit
		return line, nil
	})
	q := housePlayerLookup{HouseLookup: g.houseLookup(), find: func(name string, _ bool) (uint32, string, bool) {
		hit, ok := names[name]
		return hit.GUID, hit.Canonical, ok
	}}
	return text, q, err
}

func (g *Game) refuseHouseWindow(p *Player, h *House, err error) {
	if err != nil && !errors.Is(err, errHouseListName) {
		g.log.Warn("Could not resolve house access list", "house", h.id, "error", err)
	}
	p.SendCancelMessage(enums.RET_NOTPOSSIBLE)
}
