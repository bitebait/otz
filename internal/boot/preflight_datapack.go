// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/otb"
	"github.com/bitebait/otz/internal/otbm"
	"github.com/bitebait/otz/internal/script"
	"github.com/bitebait/otz/internal/tools"
	"github.com/bitebait/otz/internal/world"
)

func comparePreflightFindings(a, b preflightFinding) int {
	return cmp.Or(cmp.Compare(a.path, b.path), cmp.Compare(a.line, b.line),
		cmp.Compare(a.offset, b.offset), cmp.Compare(a.code, b.code))
}

type hintLocale uint8

const (
	hintEnglish hintLocale = iota
	hintSpanish
	hintPortuguese
	hintLocaleCount
)

func (f preflightFinding) message(locale hintLocale) string {
	location := f.path
	switch {
	case f.line > 0:
		location += fmt.Sprintf(":%d", f.line)
	case f.offset >= 0:
		location += fmt.Sprintf(" offset 0x%X", f.offset)
	}
	detail := f.detail
	if hint := preflightHint(f.code, locale); hint != "" {
		detail += " " + hint
	}
	if location != "" {
		return location + ": " + detail
	}
	return detail
}

func preflightLocale() hintLocale {
	for _, key := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		value := strings.ToLower(strings.TrimSpace(os.Getenv(key)))
		if value == "" {
			continue
		}
		language, _, _ := strings.Cut(value, ".")
		language, _, _ = strings.Cut(language, "@")
		language, _, _ = strings.Cut(strings.ReplaceAll(language, "-", "_"), "_")
		switch language {
		case "es":
			return hintSpanish
		case "pt":
			return hintPortuguese
		default:
			return hintEnglish
		}
	}
	return hintEnglish
}

func preflightHint(code string, locale hintLocale) string {
	switch code {
	case "items.otb":
		return [hintLocaleCount]string{
			"Check the items.otb from your datapack.",
			"Revisa el archivo items.otb de tu datapack.",
			"Confira o arquivo items.otb do seu datapack.",
		}[locale]
	case "items.otb_only":
		return [hintLocaleCount]string{
			"Fix the item XML before starting the server.",
			"Corrige los XML de objetos antes de iniciar el servidor.",
			"Corrija os XML de itens antes de iniciar o servidor.",
		}[locale]
	case "map.invalid":
		return [hintLocaleCount]string{
			"Check the map in your map editor.",
			"Revisa el mapa en tu editor de mapas.",
			"Confira o mapa no seu editor de mapas.",
		}[locale]
	case "paths.case":
		return [hintLocaleCount]string{
			"Match the filename case for use on Linux.",
			"En Linux, usa el nombre de archivo tal como aparece en el disco.",
			"No Linux, use o nome do arquivo tal como aparece no disco.",
		}[locale]
	default:
		return ""
	}
}

func (r *preflightReport) addDatapack(level, code, path, detail string, line int, offset int64) {
	if path != "" {
		path = filepath.ToSlash(filepath.Clean(path))
	}
	r.groups[checkDatapack] = append(r.groups[checkDatapack], preflightFinding{
		level: level, code: code, path: path, detail: detail, line: line, offset: offset,
	})
}

func (r *preflightReport) datapack(cfg *config.Config, badRoots map[string]error) {
	data := cfg.String(config.DataDirectory)
	var catalog *items.Catalog
	if badRoots[filepath.Clean(data)] == nil {
		catalog = r.inspectItems(cfg, badRoots)
	} else {
		r.addDatapack("SKIP", "items.directory", data, "item directory unavailable", 0, -1)
	}
	if cfg.AutoLootEnabled() && catalog != nil {
		game := world.NewGame(catalog, nil)
		game.Config = cfg
		if err := game.ValidateAutoLootConfig(); err != nil {
			r.add(checkConfig, "ERROR", err.Error())
		}
	} else if cfg.AutoLootEnabled() {
		r.addDatapack("SKIP", "items.autoloot", "", "AutoLoot validation needs an item catalog.", 0, -1)
	}

	path, fromData := preflightMapPath(cfg)
	if !fromData || badRoots[filepath.Clean(data)] == nil {
		r.inspectMap(data, path, cfg.String(config.MapName), catalog)
	} else {
		r.addDatapack("SKIP", "map.directory", path, "map directory unavailable", 0, -1)
	}
}

func (r *preflightReport) inspectItems(cfg *config.Config, badRoots map[string]error) *items.Catalog {
	data := cfg.String(config.DataDirectory)
	otbPath, xmlPath := data+"items/items.otb", data+"items/items.xml"
	result := items.Inspect(otbPath, xmlPath, items.Options{
		SkipItemsVersion: cfg.Bool(config.SkipItemsVersion),
		RandomizeTiles:   cfg.Bool(config.RandomizeTiles),
	})
	r.reportFilenameCase(otbPath)
	r.reportFilenameCase(xmlPath)
	if cfg.Bool(config.RandomizeTiles) {
		r.reportFilenameCase(filepath.Join(filepath.Dir(xmlPath), "randomization.xml"))
	}
	for _, f := range result.Findings {
		level := "WARN"
		switch {
		case f.Code == "items.catalog_unavailable":
			level = "SKIP"
		case f.Fatal:
			level = "ERROR"
		}
		if f.Code == "items.otb" || f.Code == "items.xml" || f.Code == "items.randomization" {
			if _, err := os.Stat(f.Path); errors.Is(err, fs.ErrNotExist) {
				if hint := r.suggestCase(data, f.Path, err); hint != "" {
					description := strings.NewReplacer("items.otb", "items OTB",
						"items.xml", "items XML", "items.randomization", "randomization XML").Replace(f.Code)
					r.add(checkPaths, "ERROR", filepath.ToSlash(f.Path)+": cannot read "+description+hint)
					continue
				}
			}
		}
		r.addDatapack(level, f.Code, f.Path, f.Detail, f.Line, f.Offset)
	}
	if result.Catalog == nil {
		return nil
	}
	if badRoots[filepath.Clean(preflightModsDir)] != nil {
		r.addDatapack("SKIP", "items.mods", preflightModsDir, "item mods unavailable", 0, -1)
		return nil
	}
	if err := script.ApplyModItems(preflightModsDir, result.Catalog); err != nil {
		r.addDatapackError("ERROR", "items.mods", preflightModsDir, err, data)
		return nil
	}
	return result.Catalog
}

func (r *preflightReport) inspectMap(data, path, name string, catalog *items.Catalog) {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		r.add(checkPaths, "ERROR", filepath.ToSlash(path)+": cannot read map"+r.suggestCase(data, path, err))
		return
	}
	r.reportFilenameCase(path)
	header, err := otbm.Inspect(path, catalog)
	for _, warning := range header.Warnings {
		r.addDatapack("WARN", "map.warning."+warning, path, warning, 0, -1)
	}
	if err != nil {
		r.addDatapackError("ERROR", "map.invalid", path, err, data)
	}
	if catalog == nil {
		r.addDatapack("SKIP", "map.catalog_unavailable", path, "map item checks need an item catalog", 0, -1)
	}
	spawnPath, housePath := header.SpawnFile, header.HouseFile
	if err == nil {
		if spawnPath == "" {
			spawnPath = otbm.DefaultSpawnFile(name)
		}
		if housePath == "" {
			housePath = otbm.DefaultHouseFile(name)
		}
	}
	if spawnPath != "" {
		_, warnings, err := datapack.LoadSpawns(spawnPath)
		r.reportMapXML(data, spawnPath, "map.spawns", warnings, err)
	}
	if housePath != "" {
		_, warnings, err := datapack.LoadHouseNodes(housePath)
		r.reportMapXML(data, housePath, "map.houses", warnings, err)
	}
}

func (r *preflightReport) reportMapXML(data, path, code string, warnings []datapack.Warning, err error) {
	r.reportFilenameCase(path)
	if err != nil {
		r.addDatapackError("WARN", code, path, err, data)
		return
	}
	for _, warning := range warnings {
		r.addDatapack("WARN", code+"."+warning.Msg, path, warning.Msg, 0, -1)
	}
}

func (r *preflightReport) addDatapackError(level, code, path string, err error, data string) {
	var mapErr *otbm.MapError
	var binaryErr *otb.Error
	var xmlErr *tools.XMLError
	var xmlContent *datapack.XMLContentError
	var pathErr *fs.PathError
	line, offset, detail := 0, int64(-1), err.Error()
	switch {
	case errors.As(err, &binaryErr):
		offset, detail = binaryErr.Offset, binaryErr.Code.String()
		if binaryErr.Err != nil {
			detail += ": " + binaryErr.Err.Error()
		}
	case errors.As(err, &mapErr):
		offset, detail = int64(mapErr.Offset), mapErr.Msg
	case errors.As(err, &xmlErr):
		path, line, detail = xmlErr.Path, xmlErr.Line, xmlErr.Msg
	case errors.As(err, &xmlContent):
		path, line, detail = xmlContent.Path, xmlContent.Line, xmlContent.Msg
	case errors.As(err, &pathErr):
		path, detail = pathErr.Path, pathErr.Err.Error()
	}
	r.addDatapack(level, code, path, detail+r.suggestCase(data, path, err), line, offset)
}

func (r *preflightReport) reportFilenameCase(path string) {
	if runtime.GOOS != "windows" {
		return
	}
	if _, err := os.Stat(path); err != nil {
		return
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return
	}
	for current := abs; ; {
		parent, name := filepath.Dir(current), filepath.Base(current)
		if parent == current {
			return
		}
		entries, err := os.ReadDir(parent)
		if err == nil && !slices.ContainsFunc(entries, func(entry fs.DirEntry) bool { return entry.Name() == name }) {
			for _, entry := range entries {
				if entry.Name() != name && strings.EqualFold(entry.Name(), name) {
					r.addDatapack("WARN", "paths.case", path, fmt.Sprintf("found %q on disk.", entry.Name()), 0, -1)
					return
				}
			}
		}
		current = parent
	}
}
