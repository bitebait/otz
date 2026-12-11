// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/db"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/items"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/tools"
)

func (s *Server) openDatabase() (db.Options, error) {
	cfg := s.Config
	s.out.line(">> Starting SQL connection")
	options := db.Options{
		Type:         cfg.String(config.SqlType),
		File:         cfg.String(config.SqlFile),
		Host:         cfg.String(config.SqlHost),
		Port:         int(cfg.Number(config.SqlPort)),
		User:         cfg.String(config.SqlUser),
		Pass:         cfg.String(config.SqlPass),
		Name:         cfg.String(config.SqlDb),
		KeepAlive:    time.Duration(cfg.Number(config.SqlKeepalive)) * time.Second,
		ReadTimeout:  time.Duration(cfg.Number(config.MysqlReadTimeout)) * time.Second,
		WriteTimeout: time.Duration(cfg.Number(config.MysqlWriteTimeout)) * time.Second,
		Logger:       s.slog,
	}
	engine := strings.ToLower(options.Type)
	if engine == "sqlite" && options.File == defaultSQLiteFile && canInstallDefault(initSQLiteSchema, options.File) {
		s.out.line(">> Initializing new SQLite database \"theforgottenserver.s3db\" (Account Manager: 1/1)...")
		if err := initSQLite(context.Background(), options.File); err != nil {
			return db.Options{}, s.startupError("Could not initialize SQLite database. " + err.Error())
		}
		s.sqliteAutoInitialized = true
	}
	h, err := db.Open(options)
	if err != nil {
		var detail string
		switch engine {
		case "sqlite":
			fileErr := preflightReadPath(options.File, false)
			if fileErr == nil {
				fileErr = err
			}
			detail = sqliteFileProblem(cfg, fileErr) + " " + err.Error()
		case "mysql":
			detail = preflightDBProblem(cfg, engine, err)
		default:
			detail = databaseEngineProblem(engine) + " " + err.Error()
		}
		return db.Options{}, s.startupError("Could not open the database. " + detail)
	}
	s.DB = h
	// Report the packet limit here so startup uses the same guidance as --check.
	if h.Engine() == db.EngineMySQL && cfg.Bool(config.HouseStorage) {
		s.warnHousePacketLimit()
	}
	m := db.NewManager(h, db.ManagerConfig{
		SQLDB:                 cfg.String(config.SqlDb),
		Encryption:            cfg.Number(config.Encryption),
		Bcrypt:                cfg.AuthModern().Bcrypt,
		BcryptLegacyType:      cfg.AuthModern().LegacyType,
		AccountManager:        cfg.Bool(config.AccountManager),
		GenerateAccountSalt:   cfg.Bool(config.GenerateAccountSalt),
		IngameGuildManagement: cfg.Bool(config.IngameGuildManagement),
		Encrypt: func(str string, typ int32, upper bool) string {
			return tools.Encrypt(str, enums.Encryption(typ), upper)
		},
	}, s.slog)
	if err := m.Startup(cfg.Bool(config.OptimizeDatabase)); err != nil {
		if h.Engine() == db.EngineMySQL && errors.Is(err, db.ErrDatabaseEmpty) {
			return db.Options{}, s.startupError("The database you have specified in config.lua is empty. " + mysqlSchemaImportHint + ".")
		}
		return db.Options{}, s.startupError(err.Error())
	}
	return options, nil
}

func (s *Server) warnHousePacketLimit() {
	const column = "packet_limit"
	result, err := s.DB.StoreQuery("SELECT @@SESSION.max_allowed_packet AS " + column)
	if err != nil || result == nil {
		return
	}
	defer result.Close()
	if warning := housePacketWarning(result.Int(column), true); warning != "" {
		s.out.line("> WARNING: MySQL max_allowed_packet is " + warning)
	}
}

func (s *Server) loadItems() error {
	cfg := s.Config
	data := cfg.String(config.DataDirectory)
	otb, xml := data+"items/items.otb", data+"items/items.xml"
	s.out.line(">> Loading items (OTB)")
	opt := items.Options{
		SkipItemsVersion: cfg.Bool(config.SkipItemsVersion),
		RandomizeTiles:   cfg.Bool(config.RandomizeTiles),
	}
	var cat *items.Catalog
	var warns []items.Warning
	var err error
	if s.prepared != nil {
		cat, warns = s.prepared.newCatalog(otb, xml, opt)
	}
	if cat == nil {
		cat, warns, err = items.Load(otb, xml, opt)
	}
	i := 0
	for i < len(warns) && strings.Contains(warns[i].Msg, "Items::loadFromOtb]") {
		s.out.line(warns[i].Msg)
		i++
	}
	if err != nil && strings.HasPrefix(err.Error(), "items: loading "+otb+":") {
		return s.startupError("Unable to load items (OTB)!")
	}
	s.out.line(">> Loading items (XML)")
	for ; i < len(warns); i++ {
		s.out.line(warns[i].Msg)
	}
	if err != nil {
		s.out.line("Unable to load items (XML)! Continue? (y/N)")
		if !s.confirm() {
			return s.startupError("Unable to load items (XML)!")
		}
		if cat, err = s.otbOnlyCatalog(otb, items.Options{
			SkipItemsVersion: cfg.Bool(config.SkipItemsVersion),
			RandomizeTiles:   cfg.Bool(config.RandomizeTiles),
		}); err != nil {
			return s.startupError("Unable to load items (XML)!")
		}
	}
	s.Items = cat
	return nil
}

func (s *Server) otbOnlyCatalog(otb string, opt items.Options) (*items.Catalog, error) {
	dir, err := os.MkdirTemp("", "tfs-items-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	xmlPath := filepath.Join(dir, "items.xml")
	if err := os.WriteFile(xmlPath, []byte("<?xml version=\"1.0\"?>\n<items></items>\n"), 0o600); err != nil {
		return nil, err
	}
	opt.RandomizationPath = filepath.Join(dir, "randomization.xml")
	if err := os.WriteFile(opt.RandomizationPath, []byte("<?xml version=\"1.0\"?>\n<randomization></randomization>\n"), 0o600); err != nil {
		return nil, err
	}
	cat, _, err := items.Load(otb, xmlPath, opt)
	return cat, err
}

func (s *Server) initStore(options db.Options) error {
	layout, warnings, err := persist.PrepareStorage(s.DB)
	if err != nil {
		return err
	}
	for _, warning := range warnings {
		s.out.line("> WARNING: " + warning.Error())
	}
	s.scriptDeps.PlayerTextStorageDisabled = !layout.PlayerTextEnabled()
	s.scriptDeps.GlobalTextStorageDisabled = !layout.GlobalTextEnabled()

	cfg := s.Config
	storeConfig := persist.Config{
		StorageLayout:         &layout,
		Holder:                s.ConfigHolder,
		GenerateAccountSalt:   cfg.Bool(config.GenerateAccountSalt),
		TileBasedHouseStorage: cfg.String(config.HouseDataStorage) == "binary-tilebased",
		WorldID:               cfg.Number(config.WorldId),
		StoreDirection:        cfg.Bool(config.StoreDirection),
		UseBlackSkull:         cfg.Bool(config.UseBlackSkull),
		Blessings:             cfg.Bool(config.Blessings),
		BlessingOnlyPremium:   cfg.Bool(config.BlessingOnlyPremium),
		IngameGuildManagement: cfg.Bool(config.IngameGuildManagement),
		VIPListPerPlayer:      cfg.Bool(config.ViplistPerPlayer),
		AllowClones:           cfg.Number(config.AllowClones),
		BlackSkullDeathHealth: cfg.Number(config.BlackSkullDeathHealth),
		BlackSkullDeathMana:   cfg.Number(config.BlackSkullDeathMana),
		Groups:                &s.groupFlags,
		Logger:                s.slog,
	}
	s.initPersistence(storeConfig, options)
	return nil
}
