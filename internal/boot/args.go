// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"fmt"
	"io"
	"runtime"
	"runtime/debug"
	"strings"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/tools"
)

const helpText = `Usage:
  otz [options]

Modes:
  -h, --help              Show this help.
  -v, --version           Show version, build, platform, and compatibility.
  --check                 Read-only: config, paths, DB, Lua, and datapack.
  --check --fix-case      Preview and confirm datapack case (Linux TTY).
  --init-sqlite [FILE]    Create a SQLite database from schemas/sqlite.sql.
                          Defaults to sqlFile or theforgottenserver.s3db.
                          Bundled Account Manager: account 1, password 1.

Configuration:
  --config FILE           Load a configuration file (default: config.lua).
  --data-directory DIR    Load game data from a different directory.
  --closed                Start with player logins disabled.
  --no-script             Skip loading the main script systems.

Network:
  --ip ADDRESS            Set the server address advertised to clients.
  --login-port PORT       Set the login listener port.
  --game-port PORT        Set the game listener port.
  --admin-port PORT       Set the admin listener port.
  --manager-port PORT     Set the manager listener port.
  --status-port PORT      Set the status listener port.

Deploy control (Linux, opt-in):
  --admission-control-socket=PATH
                          Serve admission control on this absolute Unix
                          socket path. Its directory must be mode 0700.
                          Both admissions start closed. Off by default.

Output & Runtime:
  --no-color              Disable ANSI colors.
  --runfile FILE          Write the server PID to a file while running.
  --log FILE              Write server output to FILE.
                          Relative: under logsDirectory. Absolute: as given.
                          0, false, or no turn it off.
                          An empty value keeps the config.lua setting.

Environment:
  NO_COLOR or CI set to a non-empty value, and TERM=dumb, disable colors.
  Locale for --check: LC_ALL > LC_MESSAGES > LANG (EN/ES/PT-BR, default EN).

First run:
  Without --config, startup copies config.lua.dist if config.lua is missing.
  With SQLite selected and sqlFile set to theforgottenserver.s3db, startup
  creates it from schemas/sqlite.sql if missing. Existing files are kept.

Examples:
  Options with a value accept both --flag VALUE and --flag=VALUE.
  If a value contains =, use --flag VALUE (--config a=b.lua).
  otz --config=server.lua --login-port=7171
`

type cliMode uint8

const (
	cliServe cliMode = iota
	cliCheck
	cliInitSQLite
	cliExit
	cliInvalid
)

type cliArgs struct {
	config.Overrides
	mode       cliMode
	sqliteFile string
	fixCase    bool

	admissionSocket string
	admissionSet    bool
}

// ParseArgs mirrors argumentsHandler; missing values default to empty string.
func ParseArgs(args []string, w io.Writer) (config.Overrides, bool) {
	cli := parseArgs(args, w)
	return cli.Overrides, cli.mode == cliServe || cli.mode == cliCheck
}

func parseArgs(args []string, w io.Writer) cliArgs {
	var cli cliArgs
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "-h", "--help":
			_, _ = io.WriteString(w, helpText)
			cli.mode = cliExit
			return cli
		case "-v", "--version":
			printVersion(w)
			cli.mode = cliExit
			return cli
		case "--check":
			cli.setMode(cliCheck)
			continue
		case "--fix-case":
			cli.fixCase = true
			continue
		}
		key, val, hasEquals := strings.Cut(args[i], "=")
		switch key {
		case "--config", "--init-sqlite", "--data-directory", "--ip",
			"--login-port", "--game-port", "--admin-port", "--manager-port", "--status-port", "--runfile", "--log", "--admission-control-socket":
			if !hasEquals && i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
				i++
				val = args[i]
			}
		}
		if hasEquals && key != "--init-sqlite" && key != "--admission-control-socket" {
			val, _, _ = strings.Cut(val, "=") // argumentsHandler uses only the second field.
		}
		switch key {
		case "--init-sqlite":
			cli.setMode(cliInitSQLite)
			cli.sqliteFile = val
		case "--config":
			cli.ConfigFile = val
		case "--data-directory":
			cli.DataDirectory = val
		case "--ip":
			cli.IP = val
		case "--login-port":
			cli.LoginPort = tools.Atoi(val)
		case "--game-port":
			cli.GamePort = tools.Atoi(val)
		case "--admin-port":
			cli.AdminPort = tools.Atoi(val)
		case "--manager-port":
			cli.ManagerPort = tools.Atoi(val)
		case "--status-port":
			cli.StatusPort = tools.Atoi(val)
		case "--runfile":
			cli.RunFile = val
		case "--log":
			cli.OutputLog = val
		case "--closed":
			cli.Closed = true
		case "--no-script":
			cli.NoScript = true
		case "--admission-control-socket":
			cli.admissionSet = true
			cli.admissionSocket = val
		}
	}
	if cli.fixCase && cli.mode != cliCheck {
		cli.mode = cliInvalid
	}
	return cli
}

func (a *cliArgs) setMode(mode cliMode) {
	if a.mode == cliServe || a.mode == mode {
		a.mode = mode
	} else {
		a.mode = cliInvalid
	}
}

func printVersion(out io.Writer) {
	var settings []debug.BuildSetting
	if info, ok := debug.ReadBuildInfo(); ok {
		settings = info.Settings
	}
	_, _ = fmt.Fprintf(out, "%s %s\nBuild: %s (%s)\nPlatform: %s/%s\nCompatibility: %s\n",
		SoftwareName, enums.Version(), vcsBuildRevision(settings), runtime.Version(), runtime.GOOS, runtime.GOARCH, compatibility)
}

func vcsBuildRevision(settings []debug.BuildSetting) string {
	revision := "revision unavailable"
	modified := false
	for _, setting := range settings {
		switch setting.Key {
		case "vcs.revision":
			revision = setting.Value
		case "vcs.modified":
			modified = setting.Value == "true"
		}
	}
	if modified {
		revision += "-dirty"
	}
	return revision
}
