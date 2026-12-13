// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"fmt"
	"io"
	"regexp"
	"runtime/debug"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/enums"
)

func TestParseArgsCheckAndConfig(t *testing.T) {
	for _, tc := range []struct {
		name   string
		args   []string
		config string
		closed bool
	}{
		{"separate", []string{"--check", "--config", "custom config.lua"}, "custom config.lua", false},
		{"last wins", []string{"--config=first.lua", "--config", "last.lua", "--check"}, "last.lua", false},
		{"reset", []string{"--config=first.lua", "--config", "--check", "--closed"}, "", true},
		{"empty", []string{"--config", "first.lua", "--config=", "--check"}, "", false},
		{"equals uses first segment", []string{"--config=custom=config.lua", "--check"}, "custom", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cli := parseArgs(tc.args, io.Discard)
			if cli.mode != cliCheck || cli.ConfigFile != tc.config || cli.Closed != tc.closed {
				t.Fatalf("options = %+v", cli)
			}
		})
	}
}

func TestParseArgsHandlesOverridesAndHelp(t *testing.T) {
	var out strings.Builder
	ov, ok := ParseArgs([]string{"--config=a.lua", "--ip=10.0.0.1", "--login-port=7000", "--game-port=7001", "--status-port=7002",
		"--manager-port=7003", "--admin-port=7004", "--runfile=r", "--log=l", "--closed", "--no-script", "--data-directory=d", "--bogus=1", "--config"}, &out)
	if !ok || out.Len() != 0 {
		t.Fatalf("ok=%v out=%q", ok, out.String())
	}
	want := config.Overrides{ConfigFile: "", DataDirectory: "d", IP: "10.0.0.1", LoginPort: 7000, GamePort: 7001, StatusPort: 7002,
		ManagerPort: 7003, AdminPort: 7004, RunFile: "r", OutputLog: "l", Closed: true, NoScript: true}
	if ov != want { // A trailing "--config" without a value clears the previous one, matching C++ reading "".
		t.Errorf("ov = %+v", ov)
	}
	if _, ok := ParseArgs([]string{"--help"}, &out); ok || !strings.HasPrefix(out.String(), "Usage:\n  otz [options]\n") {
		t.Errorf("--help: ok=%v out=%q", ok, out.String())
	}
	outText := out.String()
	if strings.ContainsRune(outText, '\t') {
		t.Error("--help contains a tab")
	}
	requireInOrder(t, outText, "Usage:", "Modes:", "Configuration:", "Network:",
		"Output & Runtime:", "Environment:", "First run:", "Examples:")
	requireInOrder(t, outText,
		"Defaults to sqlFile or theforgottenserver.s3db.",
		"NO_COLOR or CI set to a non-empty value, and TERM=dumb, disable colors.",
		"LC_ALL > LC_MESSAGES > LANG (EN/ES/PT-BR, default EN).",
		"both --flag VALUE and --flag=VALUE")
	for _, opt := range []struct{ label, description string }{
		{"-h, --help", "Show this help."},
		{"-v, --version", "Show version, build, platform, and compatibility."},
		{"--check", "Read-only: config, paths, DB, Lua, and datapack."},
		{"--check --fix-case", "Preview and confirm datapack case (Linux TTY)."},
		{"--init-sqlite [FILE]", "Create a SQLite database from schemas/sqlite.sql."},
		{"--config FILE", "Load a configuration file (default: config.lua)."},
		{"--data-directory DIR", "Load game data from a different directory."},
		{"--closed", "Start with player logins disabled."},
		{"--no-script", "Skip loading the main script systems."},
		{"--ip ADDRESS", "Set the server address advertised to clients."},
		{"--login-port PORT", "Set the login listener port."},
		{"--game-port PORT", "Set the game listener port."},
		{"--admin-port PORT", "Set the admin listener port."},
		{"--manager-port PORT", "Set the manager listener port."},
		{"--status-port PORT", "Set the status listener port."},
		{"--no-color", "Disable ANSI colors."},
		{"--runfile FILE", "Write the server PID to a file while running."},
		{"--log FILE", "Write server output to FILE."},
	} {
		t.Run(opt.label, func(t *testing.T) {
			// The description must share its line with the option and start in column 27.
			if line := fmt.Sprintf("\n  %-24s%s\n", opt.label, opt.description); !strings.Contains(outText, line) {
				t.Errorf("--help lacks %q", strings.TrimSpace(line))
			}
		})
	}
	// The mode lines must be contiguous and in order; column widths are checked below.
	modeHelp := regexp.MustCompile(`(?m)^  --check {2,}Read-only: config, paths, DB, Lua, and datapack\.\n` +
		`  --check --fix-case {2,}Preview and confirm datapack case \(Linux TTY\)\.\n` +
		`  --init-sqlite \[FILE\] {2,}Create a SQLite database from schemas/sqlite\.sql\.\n`)
	if !modeHelp.MatchString(outText) {
		t.Errorf("--help lacks the contiguous mode lines:\n%s", outText)
	}
	option := regexp.MustCompile(`^  -.*? {2,}(\S)`)
	lines := strings.Split(outText, "\n")
	var options int
	for i, line := range lines {
		if len(line) > 78 || strings.ContainsFunc(line, func(r rune) bool { return r < ' ' || r > '~' }) {
			t.Errorf("--help line is not printable ASCII within 78 columns: %q", line)
		}
		if strings.HasPrefix(line, "  -") {
			options++
			if line == "  --admission-control-socket=PATH" {
				if i+1 >= len(lines) || !strings.HasPrefix(lines[i+1], strings.Repeat(" ", 26)+"Serve admission control") {
					t.Errorf("--help wrapped option lacks column-27 description: %q", line)
				}
				continue
			}
			if indices := option.FindStringSubmatchIndex(line); indices == nil || indices[2] != 26 {
				t.Errorf("--help option description does not start in column 27: %q", line)
			}
		}
	}
	if options != 19 {
		t.Errorf("--help has %d option lines, want 19", options)
	}
}

func TestParseArgsValueForms(t *testing.T) {
	for _, tc := range []struct {
		name, value      string
		separate, equals config.Overrides
		sqlite           bool
	}{
		{name: "--config", value: "a b=c.lua", separate: config.Overrides{ConfigFile: "a b=c.lua"}, equals: config.Overrides{ConfigFile: "a b"}},
		{name: "--init-sqlite", value: "a b=c.sqlite", sqlite: true},
		{name: "--data-directory", value: "a b=c", separate: config.Overrides{DataDirectory: "a b=c"}, equals: config.Overrides{DataDirectory: "a b"}},
		{name: "--ip", value: "127.0.0.1", separate: config.Overrides{IP: "127.0.0.1"}, equals: config.Overrides{IP: "127.0.0.1"}},
		{name: "--login-port", value: "7000", separate: config.Overrides{LoginPort: 7000}, equals: config.Overrides{LoginPort: 7000}},
		{name: "--game-port", value: "7001", separate: config.Overrides{GamePort: 7001}, equals: config.Overrides{GamePort: 7001}},
		{name: "--admin-port", value: "7002", separate: config.Overrides{AdminPort: 7002}, equals: config.Overrides{AdminPort: 7002}},
		{name: "--manager-port", value: "7003", separate: config.Overrides{ManagerPort: 7003}, equals: config.Overrides{ManagerPort: 7003}},
		{name: "--status-port", value: "7004", separate: config.Overrides{StatusPort: 7004}, equals: config.Overrides{StatusPort: 7004}},
		{name: "--runfile", value: "x=y", separate: config.Overrides{RunFile: "x=y"}, equals: config.Overrides{RunFile: "x"}},
		{name: "--log", value: "x=y", separate: config.Overrides{OutputLog: "x=y"}, equals: config.Overrides{OutputLog: "x"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mode, file := cliServe, ""
			if tc.sqlite {
				mode, file = cliInitSQLite, tc.value
			}
			for _, form := range []struct {
				name string
				args []string
				want cliArgs
			}{
				{"separate", []string{tc.name, tc.value}, cliArgs{Overrides: tc.separate, mode: mode, sqliteFile: file}},
				{"equals", []string{tc.name + "=" + tc.value}, cliArgs{Overrides: tc.equals, mode: mode, sqliteFile: file}},
				{"reset by option", []string{tc.name, tc.value, tc.name, "--closed"}, cliArgs{Overrides: config.Overrides{Closed: true}, mode: mode}},
				{"reset by empty value", []string{tc.name, tc.value, tc.name, ""}, cliArgs{mode: mode}},
				{"reset by empty equals", []string{tc.name, tc.value, tc.name + "="}, cliArgs{mode: mode}},
			} {
				t.Run(form.name, func(t *testing.T) {
					if got := parseArgs(form.args, io.Discard); got != form.want {
						t.Errorf("%q = %+v, want %+v", form.args, got, form.want)
					}
				})
			}
		})
	}
	var out strings.Builder
	args := []string{"--closed", "unused", "--no-script", "--login-port", "invalid", "--game-port=7000=ignored",
		"--status-port=7001", "--status-port", "-1", "--bogus=1", "--config"}
	want := config.Overrides{Closed: true, NoScript: true, GamePort: 7000}
	if got, ok := ParseArgs(args, &out); !ok || got != want || out.Len() != 0 {
		t.Errorf("%q = %+v, %v, %q", args, got, ok, &out)
	}
}

func TestFixCaseRequiresCheckAndTerminal(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"without check", []string{"--fix-case"}, "requires --check"},
		{"with init-sqlite", []string{"--check", "--fix-case", "--init-sqlite"}, "cannot be used with --init-sqlite"},
		{"fix-case before check", []string{"--fix-case", "--check"}, "requires an interactive Linux terminal"},
		{"check before fix-case", []string{"--check", "--fix-case"}, "requires an interactive Linux terminal"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out strings.Builder
			if code := Main(tc.args, strings.NewReader("yes\n"), &out); code != 1 || !strings.Contains(out.String(), tc.want) {
				t.Errorf("%v = exit %d, %q, want %q", tc.args, code, out.String(), tc.want)
			}
		})
	}
}

func TestParseArgsReportsEngineVersionWithoutTagPrefix(t *testing.T) {
	previous := enums.SoftwareVersion
	t.Cleanup(func() { enums.SoftwareVersion = previous })
	for _, tc := range []struct {
		version, want string
	}{
		{"dev", "dev"},
		{"0.1.0", "0.1.0"},
		{"v0.1.0", "0.1.0"},
	} {
		t.Run(tc.version, func(t *testing.T) {
			enums.SoftwareVersion = tc.version
			var out strings.Builder
			if _, ok := ParseArgs([]string{"--version"}, &out); ok || !strings.HasPrefix(out.String(), "OTZ "+tc.want+"\nBuild: ") {
				t.Errorf("--version: ok=%v out=%q", ok, out.String())
			}
		})
	}
}

func TestVCSBuildRevisionReportsModifiedTree(t *testing.T) {
	revision := debug.BuildSetting{Key: "vcs.revision", Value: "abc123"}
	for _, tc := range []struct {
		name     string
		settings []debug.BuildSetting
		want     string
	}{
		{"no build info", nil, "revision unavailable"},
		{"no modified setting", []debug.BuildSetting{revision}, "abc123"},
		{"clean", []debug.BuildSetting{{Key: "vcs.modified", Value: "false"}, revision}, "abc123"},
		{"modified", []debug.BuildSetting{revision, {Key: "vcs.modified", Value: "true"}}, "abc123-dirty"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := vcsBuildRevision(tc.settings); got != tc.want {
				t.Errorf("vcsBuildRevision() = %q, want %q", got, tc.want)
			}
		})
	}
}
