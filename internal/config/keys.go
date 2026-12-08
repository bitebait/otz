// SPDX-License-Identifier: GPL-3.0-or-later

// Code generated from the TFS 0.4 config key order. Do not edit by hand.

package config

// StringKey identifies a slot in the configuration's text settings.
type StringKey int

const (
	DummyStr StringKey = iota
	ConfigFile
	MapName
	HouseRentPeriod
	LoginMsg
	FirstMsg
	ServerName
	OwnerName
	OwnerEmail
	Url // URL
	Location
	Ip   // IP
	Motd // MOTD
	WorldType
	SqlHost
	SqlUser
	SqlPass
	SqlDb
	DefaultPriority
	SqlType
	SqlFile
	EncryptionType
	EncryptionKey
	MapAuthor
	Runfile
	OutputLog
	DataDirectory
	LogsDirectory
	PrefixChannelLogs
	CoresUsed
	MailboxDisabledTowns
	ManagerPassword
	AdminPassword
	AdminEncryption
	AdminEncryptionData
	lastStringConfig StringKey = iota
)

// NumberKey identifies a slot in the configuration's signed integer settings.
type NumberKey int

const (
	LoginTries NumberKey = iota
	RetryTimeout
	LoginTimeout
	LoginPort
	GamePort
	AdminPort
	StatusPort
	ManagerPort
	SqlPort
	SqlKeepalive
	MaxPlayers
	PzLocked
	HuntingDuration
	DefaultDespawnrange
	DefaultDespawnradius
	RateSpawn
	DefaultTownId
	AllowClones
	GlobalsaveH
	GlobalsaveM
	StartLevel
	StartMagiclevel
	HousePrice
	HighscoresTop
	MaxMessagebuffer
	HighscoresUpdatetime
	ActionsDelayInterval
	ExActionsDelayInterval
	CriticalHitChance
	ProtectionLevel
	Encryption
	StatusqueryTimeout
	LevelToFormGuild
	MinGuildname
	MaxGuildname
	LevelToBuyHouse
	HousesPerAccount
	WhiteSkullTime
	RedSkullLength
	BlackSkullLength
	MaxViolationcommentSize
	NotationsToBan
	WarningsToFinalban
	WarningsToDeletion
	BanLength
	KillsBanLength
	FinalbanLength
	IpbanishmentLength
	MaxPlayerSummons
	FieldOwnership
	WorldId
	ExtraPartyPercent
	ExtraPartyLimit
	MysqlReadTimeout
	MysqlWriteTimeout
	PartyRadiusX
	PartyRadiusY
	PartyRadiusZ
	LoginProtection
	StairhopDelay
	RateStaminaLoss
	StaminaLimitTop
	StaminaLimitBottom
	BlessReductionBase
	BlessReductionDecrement
	BlessReduction
	NiceLevel
	ExperienceColor
	GuildPremiumDays
	PushCreatureDelay
	DeathContainer
	MaximumDoorLevel
	DeathAssists
	RedDailyLimit
	RedWeeklyLimit
	RedMonthlyLimit
	BlackDailyLimit
	BlackWeeklyLimit
	BlackMonthlyLimit
	BanDailyLimit
	BanWeeklyLimit
	BanMonthlyLimit
	BlackSkullDeathHealth
	BlackSkullDeathMana
	DeathlistRequiredTime
	ExperienceShareActivity
	TileLimit
	ProtectionTileLimit
	HouseTileLimit
	SquareColor
	LootMessage
	LootMessageType
	NameReportType
	HealthHealingColor
	ManaHealingColor
	HouseCleanOld
	ManagerConnectionsLimit
	AdminConnectionsLimit
	ViplistDefaultLimit
	ViplistDefaultPremiumLimit
	StaminaDestroyLoot
	FistBaseAttack
	ExhaustOnbuy
	ExhaustOnsell
	ExhaustChangeoufit
	lastNumberConfig NumberKey = iota
)

// DoubleKey identifies a slot in the configuration's floating-point settings.
type DoubleKey int

const (
	RateExperience DoubleKey = iota
	RateSkill
	RateMagic
	RateLoot
	PartyDifference
	CriticalHitMul
	RateStaminaGain
	RateStaminaThreshold
	RateStaminaAbove
	RateStaminaUnder
	EfpMinThreshold
	EfpMaxThreshold
	RatePvpExperience
	RateMonsterHealth
	RateMonsterMana
	RateMonsterAttack
	RateMonsterDefense
	FormulaLevel
	FormulaMagic
	lastDoubleConfig DoubleKey = iota
)

// BoolKey identifies a slot in the configuration's flags.
type BoolKey int

const (
	GlobalsaveEnabled BoolKey = iota
	ScriptSystem
	StartClosed
	StartChoosevoc
	StartChoosetown
	OnOrOffCharlist
	OnePlayerOnAccount
	RemoveWeaponAmmo
	RemoveWeaponCharges
	RemoveRuneCharges
	RandomizeTiles
	ShutdownAtGlobalsave
	CleanMapAtGlobalsave
	FreePremium
	GenerateAccountNumber
	BankSystem
	InitPremiumUpdate
	TeleportSummons
	TeleportPlayerSummons
	PvpTileIgnoreProtection
	DisplayCriticalHit
	AdvancingSkillLevel
	CleanProtectedZones
	SpellNameInsteadWords
	EmoteSpells
	ReplaceKickOnLogin
	PremiumForPromotion
	ShowHealingDamage
	BroadcastBanishments
	SaveGlobalStorage
	IngameGuildManagement
	HouseBuyAndSell
	HouseNeedPremium
	HouseRentasprice
	HousePriceasrent
	AccountManager
	NamelockManager
	AllowChangeoutfit
	CannotAttackSameLookfeet
	AimbotHotkeyEnabled
	ForceCloseSlowConnection
	ExperienceStages
	Blessings
	BlessingOnlyPremium
	BedRequirePremium
	AllowChangecolors
	LoginOnlyLoginserver
	StopAttackAtExit
	DisableOutfitsPrivileged
	OptimizeDatabase
	StoreTrash
	HouseStorage
	TruncateLog
	TracerBox
	StoreDirection
	DisplayLogging
	StaminaBonusPremium
	BanUnknownBytes
	AllowChangeaddons
	GhostInvisibleEffect
	ShowHealingDamageMonster
	CheckCorpseOwner
	BufferSpellFailure
	ConfirmOutdatedVersion
	PremiumSkipWait
	GuildHalls
	DeathList
	GhostSpellEffects
	PvpzoneAddmanaspent
	UseBlackSkull
	UseFragHandler
	AllowFightback
	ViplistPerPlayer
	ManagerLocalhostOnly
	ManagerLogs
	AdminLogs
	AdminLocalhostOnly
	AdminRequireLogin
	AddonsPremium
	OptionalWarAttackAlly
	EnableCast
	SkipItemsVersion
	BindOnlyGlobalAddress
	lastBoolConfig BoolKey = iota
)
