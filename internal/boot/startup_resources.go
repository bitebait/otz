// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"strconv"
	"strings"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/dispatch"
	"github.com/bitebait/otz/internal/netmsg"
	"github.com/bitebait/otz/internal/textlog"
	"github.com/bitebait/otz/internal/world"
)

func (s *Server) prepareStartup(stdout io.Writer) error {
	if s.opts.Root != "" {
		if err := os.Chdir(s.opts.Root); err != nil {
			return s.startupError("Unable to enter " + s.opts.Root + ": " + err.Error())
		}
	}
	s.Status.SetState(world.GAMESTATE_STARTUP)

	if os.Getuid() == 0 || os.Geteuid() == 0 {
		s.out.line("> WARNING: " + SoftwareName + " has been executed as super user! It is recommended to run as a normal user.")
		s.out.line("Continue? (y/N)")
		if !s.confirm() {
			return s.startupError("Aborted.")
		}
	}

	// Write the banner as one block so timestamps do not shift the artwork.
	_, _ = io.WriteString(stdout, startupBanner()+"\n")
	return s.loadConfig(stdout)
}

func (s *Server) loadConfig(stdout io.Writer) error {
	ov := s.opts.Overrides
	file := ov.ConfigFile
	if file == "" {
		file = config.DefaultFile
		const template = "config.lua.dist"
		if canInstallDefault(template, file) {
			s.out.line(">> Creating config.lua from config.lua.dist...")
			if err := installDefaultConfig(template, file); err != nil {
				return s.startupError("Could not create config.lua from config.lua.dist. " + err.Error())
			}
		}
	}
	s.out.line(">> Loading config (" + file + ")")
	cfg, err := config.LoadWith(file, ov)
	if err != nil {
		return s.startupError(configProblem(err))
	}
	if err := s.checkStartupConfig(cfg); err != nil {
		return err
	}
	s.Config = cfg
	s.ConfigHolder = config.NewHolder(cfg)
	obs := cfg.Observability()
	s.Queue = dispatch.New(dispatch.Options{
		Logger:              s.slog,
		SlowTickThreshold:   obs.SlowTickThreshold,
		ObserveTaskDuration: obs.MetricsListen.IsValid(),
		AfterTask: func() {
			if s.endGameFrame != nil {
				s.endGameFrame()
			}
		},
	})
	s.metricsQueue.Store(s.Queue)

	s.out.line(">> Opening logs")
	s.newScriptRuntime(stdout)
	s.Scripts.InitManager()
	s.metricsScripts.Store(s.Scripts)
	lg := textlog.New(textlog.Options{
		LogsDir:      cfg.String(config.LogsDirectory),
		OutputLog:    cfg.String(config.OutputLog),
		TruncateLog:  cfg.Bool(config.TruncateLog),
		Console:      stdout,
		ConfigLoaded: true,
	})
	if err := lg.Open(); err != nil {
		s.out.line("> WARNING: Unable to open logs: " + err.Error())
	}
	s.Logger = lg
	s.out.set(lg)
	return nil
}

func canInstallDefault(source, destination string) bool {
	if _, err := os.Lstat(destination); !errors.Is(err, os.ErrNotExist) {
		return false
	}
	info, err := os.Stat(source)
	return err == nil && info.Mode().IsRegular()
}

func installDefaultConfig(source, destination string) error {
	contents, err := os.ReadFile(source)
	if err != nil {
		return err
	}
	temp, err := os.CreateTemp(".", ".otz-config-*.tmp")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(temp.Name()) }()
	if _, err := temp.Write(contents); err != nil {
		return errors.Join(err, temp.Close())
	}
	if err := errors.Join(temp.Sync(), temp.Close()); err != nil {
		return err
	}
	return publishFileExclusive(temp.Name(), destination)
}

func (s *Server) checkStartupConfig(cfg *config.Config) error {
	const warningLimit = 10
	diagnostics := config.Validate(cfg)
	for _, diagnostic := range diagnostics[:min(len(diagnostics), warningLimit)] {
		s.out.line("> WARNING: " + configKeyWarning(diagnostic))
	}
	if extra := len(diagnostics) - warningLimit; extra > 0 {
		s.out.line(fmt.Sprintf("> WARNING: ... and %d more; run otz --check", extra))
	}
	if warning := encryptionWarning(cfg); warning != "" {
		s.out.line("> WARNING: " + warning)
	}
	if file := cfg.String(config.ConfigFile); file != "" && cfg.ClientEncoding() != config.ClientEncodingLatin1 {
		if scan, err := datapack.ScanEncoding(file, "", ""); err == nil && len(scan.Findings) != 0 {
			s.out.printf("> WARNING: %q contains non-ASCII UTF-8 text (first at line %d) with clientEncoding = \"raw\". Set clientEncoding = \"latin1\" for 8.60 clients that use Latin-1. Run otz --check to inspect text sources.\n", file, scan.Findings[0].Line)
		}
	}
	if problem := databaseEngineProblem(strings.ToLower(cfg.String(config.SqlType))); problem != "" {
		return s.startupError(fmt.Sprintf("Could not open the database. %s Found sqlType %q.", problem, cfg.String(config.SqlType)))
	}
	if s.opts.preparedDatapack != nil {
		return nil
	}
	data := cfg.String(config.DataDirectory)
	for _, check := range []struct{ path, recovery string }{
		{data, "Set dataDirectory to the datapack directory."},
		{data + "items/items.otb", "Install the datapack's items/items.otb under dataDirectory."},
		{data + "items/items.xml", "Install the datapack's items/items.xml under dataDirectory."},
		{preflightModsDir, "Create the mods directory in the server root or restore it from the datapack."},
	} {
		if _, err := os.Stat(check.path); errors.Is(err, os.ErrNotExist) {
			return s.startupError(fmt.Sprintf("Required path %q is missing. %s", check.path, check.recovery))
		}
	}
	if path, fromData := preflightMapPath(cfg); fromData {
		if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
			return s.startupError(fmt.Sprintf("Map %q is missing. Set mapName to a map in world/ or under dataDirectory/world/.", path))
		}
	}
	return nil
}

func (s *Server) writeRunfile() {
	p := s.Config.String(config.Runfile)
	switch p {
	case "", "0", "false", "no":
		return
	}
	s.runfile = p
	if err := os.WriteFile(p, []byte(strconv.Itoa(os.Getpid())), 0o644); err != nil {
		s.out.printf("> WARNING: Could not write runfile %q: %v\n", p, err)
	}
}

func (s *Server) logEncryption() {
	if s.Config.AuthModern().Bcrypt {
		s.out.line("> Using bcrypt encryption")
		return
	}
	switch s.Config.Number(config.Encryption) {
	case config.EncryptionMD5:
		s.out.line("> Using MD5 encryption")
	case config.EncryptionSHA1:
		s.out.line("> Using SHA1 encryption")
	case config.EncryptionSHA256:
		s.out.line("> Using SHA256 encryption")
	case config.EncryptionSHA512:
		s.out.line("> Using SHA512 encryption")
	default:
		s.out.line("> Using plaintext encryption")
	}
}

func (s *Server) startResources() error {
	cfg := s.Config
	s.Game = world.NewGame(nil, s.slog)
	s.metricsGame.Store(s.Game)
	if obs := cfg.Observability(); obs.MetricsListen.IsValid() {
		addr := obs.MetricsListen
		if s.opts.ForceLoopback && !addr.Addr().Unmap().IsLoopback() {
			addr = netip.AddrPortFrom(netip.AddrFrom4([4]byte{127, 0, 0, 1}), addr.Port())
		}
		metrics, err := startMetricsServer(addr, obs.EnablePprof, s.metricsSnapshot, func() bool {
			return s.Status.State() == world.GAMESTATE_SHUTDOWN
		})
		if err != nil {
			return s.startupError(err.Error())
		}
		s.metrics = metrics
	}
	s.writeRunfile()
	s.logEncryption()

	s.out.line(">> Loading RSA key")
	s.RSA = netmsg.DefaultRSA()
	return nil
}
