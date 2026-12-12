// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"io"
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
	const checkHelp = "  --check                  Read-only: config, paths, DB, Lua, and datapack.\n" +
		"  --check --fix-case       Preview and confirm datapack case (Linux TTY).\n" +
		"  --init-sqlite [FILE]      Create a SQLite database from schemas/sqlite.sql.\n"
	if strings.ContainsRune(out.String(), '\t') || !strings.Contains(out.String(), checkHelp) {
		t.Errorf("--help has misaligned --check guidance:\n%s", &out)
	}
	for line := range strings.SplitSeq(out.String(), "\n") {
		if len(line) > 78 || strings.ContainsFunc(line, func(r rune) bool { return r < ' ' || r > '~' }) {
			t.Errorf("--help line is not printable ASCII within 78 columns: %q", line)
		}
	}
}

func TestFixCaseRequiresCheckAndTerminal(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"--fix-case"}, "requires --check"},
		{[]string{"--check", "--fix-case", "--init-sqlite"}, "cannot be used with --init-sqlite"},
		{[]string{"--fix-case", "--check"}, "requires an interactive Linux terminal"},
		{[]string{"--check", "--fix-case"}, "requires an interactive Linux terminal"},
	} {
		var out strings.Builder
		if code := Main(tc.args, strings.NewReader("yes\n"), &out); code != 1 || !strings.Contains(out.String(), tc.want) {
			t.Errorf("%v = exit %d, %q, want %q", tc.args, code, out.String(), tc.want)
		}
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
