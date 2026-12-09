// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/script"
	"github.com/bitebait/otz/internal/tools"
	"github.com/bitebait/otz/internal/world"
)

const preflightModsDir = "mods/"

const (
	checkConfig = iota
	checkPaths
	checkDB
	checkEncryption
	checkSQLMode
	checkPacket
	checkTables
	checkEncoding
	checkLua
)

var preflightGroups = [...]string{"config", "paths", "db", "encryption", "sql_mode", "max_allowed_packet", "tables", "encoding", "lua"}
var preflightNewlines = strings.NewReplacer("\r", `\r`, "\n", `\n`)

type preflightFinding struct {
	level, detail string
}

type preflightReport struct {
	groups [len(preflightGroups)][]preflightFinding
	fixes  []caseFix
}

func (r *preflightReport) add(group int, level, detail string) {
	r.groups[group] = append(r.groups[group], preflightFinding{level, detail})
}

func (r *preflightReport) write(out io.Writer) int {
	failures, warnings := 0, 0
	var output strings.Builder
	for i, group := range r.groups {
		if len(group) == 0 {
			group = []preflightFinding{{"OK", "passed"}}
		}
		for _, f := range group {
			switch f.level {
			case "ERROR":
				failures++
			case "WARN":
				warnings++
			}
			fmt.Fprintf(&output, "%s %s %s\n", f.level, preflightGroups[i], preflightNewlines.Replace(f.detail))
		}
	}
	fmt.Fprintf(&output, "SUMMARY errors=%d warnings=%d\n", failures, warnings)
	n, err := io.WriteString(out, output.String())
	if err != nil || n != output.Len() || failures != 0 {
		return 1
	}
	return 0
}

// PreflightCheck reports configuration and database readiness without starting the server.
func PreflightCheck(ctx context.Context, ov config.Overrides, out io.Writer) int {
	report := inspectPreflight(ctx, ov)
	return report.write(out)
}

func inspectPreflight(ctx context.Context, ov config.Overrides) preflightReport {
	var report preflightReport
	cfg, err := config.LoadWith(config.DefaultFile, ov)
	if err != nil {
		report.add(checkConfig, "ERROR", configProblem(err))
		for i := checkPaths; i < len(preflightGroups); i++ {
			report.add(i, "SKIP", "configuration unavailable")
		}
		return report
	}

	engine := strings.ToLower(cfg.String(config.SqlType))
	report.configDiagnostics(config.Validate(cfg), engine)
	report.add(checkEncoding, "OK", fmt.Sprintf("clientEncoding = %q", cfg.ClientEncoding().String()))
	catalogSources, sqliteReadable := report.paths(cfg, engine)
	if cfg.AutoLootEnabled() {
		if err := checkAutoLoot(cfg); err != nil {
			report.add(checkConfig, "ERROR", err.Error())
		}
	}
	catalog := report.database(ctx, cfg, engine, sqliteReadable)
	dataDir := cfg.String(config.DataDirectory)
	report.tables(dataDir, catalogSources, catalog)
	report.encoding(cfg, catalogSources)
	report.luaSyntax(dataDir, catalogSources)
	return report
}

func (r *preflightReport) configDiagnostics(diagnostics []config.KeyDiagnostic, engine string) {
	engineReported := false
	for _, d := range diagnostics {
		if d.Key > "sqlType" && !engineReported {
			r.checkEngine(engine)
			engineReported = true
		}
		r.add(checkConfig, "WARN", configKeyWarning(d))
	}
	if !engineReported {
		r.checkEngine(engine)
	}
}

func configKeyWarning(d config.KeyDiagnostic) string {
	detail := d.Key + ": " + d.Kind + " configuration key"
	if d.Suggestion != "" {
		detail += "; use " + d.Suggestion
	}
	return detail
}

func checkAutoLoot(cfg *config.Config) error {
	data := cfg.String(config.DataDirectory)
	catalog, _, err := items.Load(data+"items/items.otb", data+"items/items.xml", items.Options{
		SkipItemsVersion: cfg.Bool(config.SkipItemsVersion),
		RandomizeTiles:   cfg.Bool(config.RandomizeTiles),
	})
	if err != nil {
		return err
	}
	if err := script.ApplyModItems(preflightModsDir, catalog); err != nil {
		return err
	}
	game := world.NewGame(catalog, nil)
	game.Config = cfg
	return game.ValidateAutoLootConfig()
}

func (r *preflightReport) checkEngine(engine string) {
	if problem := databaseEngineProblem(engine); problem != "" {
		r.add(checkConfig, "ERROR", problem)
	}
}

func databaseEngineProblem(engine string) string {
	if engine != "mysql" && engine != "sqlite" {
		return "Set sqlType to sqlite or mysql in the configuration."
	}
	return ""
}

func (r *preflightReport) tables(dataDir string, badRoots map[string]error, catalog preflightCatalog) {
	refs, err := datapack.ScanSQLTables(dataDir, preflightModsDir)
	if err != nil {
		writeScanError := true
		for root, pathErr := range badRoots {
			var scanPathErr, readPathErr *fs.PathError
			if (errors.As(err, &scanPathErr) && errors.As(pathErr, &readPathErr) &&
				(strings.HasPrefix(err.Error(), root+":") || filepath.Clean(scanPathErr.Path) == root) &&
				errors.Is(err, readPathErr.Err)) ||
				(errors.Is(pathErr, fs.ErrInvalid) && err.Error() == root+": not a directory") {
				writeScanError = false
				break
			}
		}
		if writeScanError {
			r.add(checkTables, "ERROR", scanErrorDetail(err))
		} else if catalog.names != nil {
			r.add(checkTables, "SKIP", "part of the script scan was unavailable")
		}
	}
	if catalog.names == nil {
		r.add(checkTables, "SKIP", "database catalog unavailable")
		return
	}
	for _, ref := range refs {
		if _, known := catalog.names[catalog.key(ref.Table)]; !known && !catalog.required(ref.Table) {
			r.add(checkTables, "WARN", fmt.Sprintf("%s:%d: table %q is absent", ref.File, ref.Line, ref.Table))
		}
	}
}

func scanErrorDetail(err error) string {
	var xml *tools.XMLError
	var path *fs.PathError
	switch {
	case errors.As(err, &xml):
		return fmt.Sprintf("%s:%d: cannot read mod XML", xml.Path, xml.Line)
	case errors.As(err, &path):
		return path.Path + ": cannot scan script files"
	default:
		return "cannot scan script files: " + err.Error()
	}
}

func (r *preflightReport) luaSyntax(dataDir string, badRoots map[string]error) {
	if badRoots[filepath.Clean(dataDir)] != nil {
		r.add(checkLua, "SKIP", filepath.ToSlash(dataDir)+": directory unavailable")
		return
	}
	modsDir := preflightModsDir
	if badRoots[filepath.Clean(modsDir)] != nil {
		modsDir = ""
	}
	for _, err := range script.CheckLuaSyntax(dataDir, modsDir) {
		detail := err.Error()
		var pathErr *fs.PathError
		if errors.As(err, &pathErr) {
			detail += r.suggestCase(dataDir, pathErr.Path, err)
		} else if path, ok := missingLuaCasePath(err); ok {
			detail += r.suggestCase(dataDir, path, fs.ErrNotExist)
		}
		r.add(checkLua, "ERROR", detail)
	}
}

func (r *preflightReport) encoding(cfg *config.Config, badRoots map[string]error) {
	dataDir, modsDir := cfg.String(config.DataDirectory), preflightModsDir
	var omittedRoots []string
	if badRoots[filepath.Clean(dataDir)] != nil {
		omittedRoots = append(omittedRoots, dataDir)
		dataDir = ""
	}
	if badRoots[filepath.Clean(modsDir)] != nil {
		omittedRoots = append(omittedRoots, modsDir)
		modsDir = ""
	}
	result, err := datapack.ScanEncoding(cfg.String(config.ConfigFile), dataDir, modsDir)
	latin1 := cfg.ClientEncoding() == config.ClientEncodingLatin1
	for _, f := range result.Findings {
		var detail string
		switch {
		case f.Kind == datapack.EncodingXMLNonLatin1:
			detail = fmt.Sprintf("non-Latin-1 character (%U) in XML; XML loader falls back to UTF-8 for this value", f.Rune)
		case !latin1 && f.Kind == datapack.EncodingLuaUTF8Latin1:
			detail = fmt.Sprintf(`Latin-1 representable UTF-8 in Lua string (%U); set clientEncoding = "latin1" for official 8.60 clients or keep "raw" for UTF-8 OTClient`, f.Rune)
		case !latin1 && f.HasFallback:
			fallback, _ := tools.ClientLatin1Fallback(f.Rune)
			detail = fmt.Sprintf(`non-Latin-1 character (%U) in Lua string; "latin1" substitutes %q. Use ASCII/Latin-1 for official 8.60 clients or keep "raw" for UTF-8 OTClient`, f.Rune, fallback)
		case !latin1:
			detail = fmt.Sprintf(`non-Latin-1 character (%U) in Lua string; "latin1" replaces it with '?'. Use ASCII/Latin-1 for official 8.60 clients or keep "raw" for UTF-8 OTClient`, f.Rune)
		case f.Kind == datapack.EncodingLuaUTF8Latin1 || f.HasFallback:
			continue
		default:
			detail = fmt.Sprintf(`non-Latin-1 character (%U) in Lua string; clientEncoding="latin1" replaces it with '?'. Use ASCII/Latin-1 or use "raw" with a UTF-8 OTClient`, f.Rune)
		}
		r.add(checkEncoding, "WARN", fmt.Sprintf("%s:%d: %s", f.File, f.Line, detail))
	}
	for _, file := range result.SkippedFiles {
		detail := "skipped (encoding scan limit reached)"
		if info, err := os.Stat(filepath.FromSlash(file)); err == nil && info.Size() > 16<<20 {
			detail = "skipped (exceeds 16 MiB scan limit)"
		}
		r.add(checkEncoding, "WARN", file+": "+detail)
	}
	if result.Omitted > 0 {
		r.add(checkEncoding, "WARN", fmt.Sprintf("%d additional encoding warning(s) omitted (limit 50 reached)", result.Omitted))
	}
	if err != nil {
		r.add(checkEncoding, "WARN", "cannot scan encoding: "+err.Error())
	}
	for _, root := range omittedRoots {
		r.add(checkEncoding, "SKIP", filepath.ToSlash(root)+": directory unavailable")
	}
}
