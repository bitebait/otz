// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"strconv"
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/datapack"
)

func (s *Server) datapackXML() datapack.XMLLoader {
	if s.prepared != nil {
		return s.prepared.xml
	}
	return nil
}

func (s *Server) loadGroups(xml string) error {
	s.out.line(">> Loading groups")
	groups, warns, err := s.datapackXML().LoadGroups(xml + "groups.xml")
	s.printWarnings(warns)
	if err != nil {
		return s.startupError("Unable to load groups!")
	}
	s.Groups = groups
	s.groupFlags.g.Store(groups)
	return nil
}

func (s *Server) loadCatalogs(xml string) error {
	s.out.line(">> Loading vocations")
	voc, warns, err := s.datapackXML().LoadVocations(xml + "vocations.xml")
	s.printWarnings(warns)
	if err != nil {
		return s.startupError("Unable to load vocations!")
	}
	s.Vocations = voc

	s.out.line(">> Loading outfits")
	outfits, warns, err := s.datapackXML().LoadOutfits(xml + "outfits.xml")
	s.printWarnings(warns)
	if err != nil {
		return s.startupError("Unable to load outfits!")
	}
	s.Outfits = outfits

	s.out.line(">> Loading chat channels")
	channels, warns, err := s.datapackXML().LoadChannels(xml+"channels.xml", voc)
	s.printWarnings(warns)
	if err != nil {
		return s.startupError("Unable to load chat channels!")
	}
	s.Channels = channels
	return nil
}

func (s *Server) loadGameServersAndStages(xml string) error {
	cfg := s.Config
	if s.opts.LoginServer {
		s.out.line(">> Loading game servers")
		gameServers, warns, err := datapack.LoadGameServers(xml + "servers.xml")
		s.printWarnings(warns)
		if err != nil {
			return s.startupError("Unable to load game servers!")
		}
		s.gameServers = gameServers
	}

	s.out.line(">> Loading experience stages")
	stages, warns, err := s.datapackXML().LoadStages(xml+"stages.xml", cfg.Bool(config.ExperienceStages), cfg.Number(config.WorldId))
	s.printWarnings(warns)
	if err != nil {
		return s.startupError("Unable to load experience stages!")
	}
	s.Stages, s.Game.Stages = stages, stages
	return nil
}

func (s *Server) printWarnings(ws []datapack.Warning) {
	for _, w := range ws {
		s.out.line(w.Msg)
	}
}

func seconds(d time.Duration) string {
	return strconv.FormatFloat(float64(d.Milliseconds())/1000, 'g', 6, 64)
}
