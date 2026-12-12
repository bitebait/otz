// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"math"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/datapack"
	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/tools"
)

func validAccountCharacterName(name string, forceUppercase bool) bool {
	if len(name) == 0 {
		return false
	}
	upper := func(c byte) bool { return c >= 'A' && c <= 'Z' }
	lower := func(c byte) bool { return c >= 'a' && c <= 'z' }
	if !upper(name[0]) && (forceUppercase || !lower(name[0])) {
		return false
	}
	space, quote, dash, repeated, previous := 1, 1, 1, 0, byte(' ')
	for i := 1; i < len(name); i++ {
		c := name[i]
		switch c {
		case ' ':
			if space <= 1 || i+1 == len(name) || name[i+1] == ' ' {
				return false
			}
			space, quote, dash = 0, 0, 0
		default:
			space++
			quote++
			dash++
			if c == '\'' {
				if quote <= 2 || i+1 == len(name) || name[i+1] == ' ' {
					return false
				}
				quote = 0
			}
			if c == '-' {
				if dash <= 2 || i+1 == len(name) || name[i+1] == ' ' {
					return false
				}
				dash = 0
			}
			if c == previous {
				repeated++
				if repeated > 2 {
					return false
				}
			} else {
				repeated = 0
			}
			previous = c
		}
		if !lower(c) && c != ' ' && c != '\'' && c != '-' && !(upper(c) && name[i-1] == ' ') {
			return false
		}
	}
	return true
}

type accountDialogue struct {
	accountID, townID             uint32
	vocationID                    uint32
	sex                           uint16
	accountName, oldName, pending string
	renamedTo                     string
	state                         [15]bool
}

const (
	accountCreationFailed = "Your account could not be created, please try again."
	accountNameInUse      = "A player with that name already exists, please choose another name."
	passwordTooShort      = "That password is too short, at least 6 digits are required. Please select a longer password."
	passwordInvalid       = "Your password contains invalid characters... please tell me another one."
)

func validAccountCredential(text string, password bool) bool {
	for _, b := range []byte(text) {
		if b >= '0' && b <= '9' || b >= 'A' && b <= 'Z' || b >= 'a' && b <= 'z' ||
			password && b >= 33 && b <= 126 {
			continue
		}
		return false
	}
	return true
}

func (p *Player) manageAccount(text string) {
	if p.g.Accounts == nil || p.g.Directory == nil || p.g.Moderation == nil {
		return
	}
	command := tools.AsLowerCaseString(strings.Trim(text, " "))
	var reply string
	var created bool
	switch p.acctManager {
	case managerNamelock:
		reply = p.manageNamelock(text, command)
	case managerAccount:
		reply = p.manageExistingAccount(text, command)
	case managerNew:
		reply, created = p.manageNewAccount(text, command)
	default:
		return
	}
	p.SendTextMessage(enums.MSG_STATUS_CONSOLE_BLUE, "Account Manager: "+reply)
	if created {
		p.acctManager = managerAccount
		p.SendTextMessage(enums.MSG_STATUS_CONSOLE_ORANGE, "Hint: Type 'account' to manage your account and if you want to start over then type 'cancel'.")
	}
}

func (p *Player) accountNameError(name string) string {
	switch {
	case len(name) < 4:
		return "Your name you want is too short, please select a longer name."
	case len(name) > 20:
		return "The name you want is too long, please select a shorter name."
	case !validAccountCharacterName(name, true):
		return "That name seems to contain invalid symbols, please choose another name."
	}
	if _, exists := p.g.Directory.PlayerExistsByName(name, true, true); exists {
		return accountNameInUse
	}
	low := tools.AsLowerCaseString(name)
	if strings.HasPrefix(low, "god ") || strings.HasPrefix(low, "cm ") || strings.HasPrefix(low, "gm ") {
		return "Your character is not a staff member, please tell me another name!"
	}
	if p.g.isReservedName(name) {
		return reservedCharacterName
	}
	return ""
}

func (p *Player) manageNamelock(text, command string) string {
	m := &p.manager
	s := &m.state
	if !s[1] {
		m.pending = strings.Trim(text, " ")
		if err := p.accountNameError(m.pending); err != "" {
			return err
		}
		s[1], s[2] = true, true
		return m.pending + ", are you sure?"
	}
	if s[2] {
		switch command {
		case "no":
			s[1], s[2] = false, false
			return "What else would you like to name your character?"
		case "yes":
			s[2] = false
			directory := p.g.Directory
			if _, exists := directory.PlayerExistsByName(m.pending, true, true); exists {
				s[1] = false
				return accountNameInUse
			}
			if p.g.isReservedName(m.pending) {
				s[1] = false
				return reservedCharacterName
			}
			guid, _, ok := directory.GetGUIDByName(m.oldName, false)
			if !ok || !directory.ChangeName(guid, m.pending, m.oldName) ||
				!p.g.Moderation.RemovePlayerBanishment(guid, persist.PlayerBanLock) {
				s[1] = false
				return "Failed to change your name, please try again."
			}
			m.renamedTo = m.pending
			if house := p.g.houseByPlayerID(guid); house != nil {
				house.updateDoorDescriptionWithOwner(m.pending)
			}
			return "Your character has been successfully renamed, you should now be able to login at it without any problems."
		}
	}
	return "Sorry, but I can't understand you, please try to repeat that!"
}

func accountPasswordError(text string) string {
	switch {
	case len(text) < 6:
		return passwordTooShort
	case !validAccountCredential(text, true):
		return passwordInvalid
	default:
		return ""
	}
}

func (p *Player) manageExistingAccount(text, command string) string {
	m, g := &p.manager, p.g
	s := &m.state
	account := g.Accounts.LoadAccount(m.accountID, false)
	yes, no := command == "yes", command == "no"
	switch {
	case command == "cancel" || command == "account" && !s[1]:
		s[1] = true
		clear(s[2:13])
		return "Do you want to change your 'password', request a 'recovery key', add a 'character', or 'delete' a character?"
	case command == "delete" && s[1]:
		s[1], s[2] = false, true
		return "Which character would you like to delete?"
	case s[2]:
		name := strings.Trim(text, " ")
		if !validAccountCharacterName(name, false) {
			return "That name contains invalid characters, try to say your name again, you might have typed it wrong."
		}
		s[2], s[3], m.pending = false, true, name
		return "Do you really want to delete the character named " + name + "?"
	case yes && s[3]:
		s[1] = true
		clear(s[2:13])
		return p.accountDeleteCharacter()
	case no && s[3]:
		s[1], s[3] = true, false
		return "Tell me what character you want to delete."
	case command == "password" && s[1]:
		s[1], s[4] = false, true
		return "Tell me your new password please."
	case s[4]:
		pass := strings.Trim(text, " ")
		if err := accountPasswordError(pass); err != "" {
			return err
		}
		s[4], s[5], m.pending = false, true, pass
		return "Should '" + pass + "' be your new password?"
	case (yes || no) && s[5]:
		s[1] = true
		clear(s[2:13])
		if no {
			return "Then not."
		}
		return p.accountSetPassword()
	}
	if reply, handled := p.manageCharacterCreation(text, command, len(account.Characters)); handled {
		return reply
	}
	switch {
	case command == "recovery key" && s[1]:
		s[1], s[10] = false, true
		return "Would you like a recovery key?"
	case (yes || no) && s[10]:
		s[1] = true
		clear(s[2:13])
		if no {
			return "Then not."
		}
		return p.accountRecoveryKey(account.RecoveryKey)
	}
	return "Please read the latest message that I have specified, I don't understand the current requested action."
}

func (p *Player) manageCharacterCreation(text, command string, characterCount int) (string, bool) {
	m := &p.manager
	s := &m.state
	yes, no := command == "yes", command == "no"
	switch {
	case command == "character" && s[1]:
		if characterCount <= 15 {
			s[1], s[6] = false, true
			return "What would you like as your character name?", true
		}
		clear(s[2:13])
		return "Your account reach the limit of 15 players, you can 'delete' a character if you want to create a new one.", true
	case s[6]:
		m.pending = strings.Trim(text, " ")
		if err := p.accountNameError(m.pending); err != "" {
			return err, true
		}
		if p.accountCreationNameBlocked(m.pending) {
			return accountChooseAnotherName, true
		}
		s[6], s[7] = false, true
		return m.pending + ", are you sure?", true
	case no && s[7]:
		s[6], s[7] = true, false
		return "What else would you like to name your character?", true
	case yes && s[7]:
		s[7], s[8] = false, true
		return "Should your character be a 'male' or a 'female'.", true
	case s[8] && (command == "female" || command == "male"):
		s[8], s[9] = false, true
		if command == "female" {
			m.sex = 0
			return "A female, are you sure?", true
		}
		m.sex = 1
		return "A male, are you sure?", true
	case no && s[9]:
		s[8], s[9] = true, false
		return "Tell me... would you like to be a 'male' or a 'female'?", true
	case yes && s[9]:
		if p.g.cfgBool(config.StartChoosevoc) {
			s[9], s[11] = false, true
			return p.accountVocations("", true), true
		}
		return p.accountChooseTown(9), true
	case s[11]:
		return p.accountVocations(command, false), true
	case yes && s[12]:
		return p.accountChooseTown(12), true
	case no && s[12]:
		s[11], s[12] = true, false
		return "No? Then what would you like to be?", true
	case s[13]:
		return p.accountTowns(command, false), true
	case yes && s[14]:
		return p.accountCreateCharacter(true), true
	case no && s[14]:
		s[13], s[14] = true, false
		return "So where do you want to live?", true
	}
	return "", false
}

func (p *Player) accountDeleteCharacter() string {
	m, g := &p.manager, p.g
	guid, result := g.Directory.DeleteCharacter(m.accountID, m.pending, g.PlayerByName(m.pending) != nil,
		func(guid uint32) bool { return g.houseByPlayerID(guid) != nil })
	switch result {
	case persist.DeleteCharacterSuccess:
		for _, player := range g.playerOrder {
			player.removeVIP(guid)
		}
		return "Your character has been deleted."
	case persist.DeleteCharacterHouse:
		return "Your character owns a house. To make sure you really want to lose your house by deleting your character, you have to login and leave the house or pass it to someone else first."
	case persist.DeleteCharacterLeader:
		return "Your character is the leader of a guild. You need to disband or pass the leadership someone else to delete your character."
	case persist.DeleteCharacterOnline:
		return "A character with that name is currently online, to delete a character it has to be offline."
	default:
		return "An error occurred while deleting your character. Either the character does not belong to you or it doesn't exist."
	}
}

func (p *Player) accountSetPassword() string {
	if !p.g.Accounts.SetPassword(p.manager.accountID, p.manager.pending) {
		return "Your password could not be changed, please try again."
	}
	return "Your password has been changed."
}

func (p *Player) accountRecoveryKey(existing string) string {
	if existing != "0" {
		return "Sorry, you already have a recovery key, for security reasons I may not give you a new one."
	}
	key := p.g.generateAccountRecoveryKey(false)
	if !p.g.Accounts.SetRecoveryKey(p.manager.accountID, key) {
		return "Your recovery key could not be saved, please try again."
	}
	return "Your recovery key is: " + key + "."
}

func (p *Player) accountChooseTown(from int) string {
	if p.g.cfgBool(config.StartChoosetown) {
		p.manager.state[from], p.manager.state[13] = false, true
		return p.accountTowns("", true)
	}
	return p.accountCreateCharacter(false)
}

func accountChoice(out *strings.Builder, prefix, name string, id uint32) {
	switch {
	case out.Len() == 0:
		out.WriteString(prefix + name)
	case id == 1:
		out.WriteString(" or " + name + ".")
	default:
		out.WriteString(", " + name)
	}
}

func (p *Player) accountVocations(command string, list bool) string {
	var out strings.Builder
	if vocs := p.g.Vocations; vocs != nil {
		for _, id := range vocs.IDs() {
			voc, _ := vocs.Lookup(id)
			if id == 0 || id != voc.FromVocation {
				continue
			}
			if list {
				accountChoice(&out, "What do you want to be... ", voc.Description, id)
			} else if command == tools.AsLowerCaseString(voc.Name) {
				out.WriteString("So you would like to be " + voc.Description + "... are you sure?")
				p.manager.vocationID = id
				p.manager.state[11], p.manager.state[12] = false, true
			}
		}
	}
	if out.Len() == 0 && !list {
		return "I don't understand what vocation you would like to be... could you please repeat it?"
	}
	return out.String()
}

func (p *Player) accountTowns(command string, list bool) string {
	var out strings.Builder
	p.g.Towns.Each(func(town *Town) {
		if town.id >= 100 {
			return
		}
		if list {
			accountChoice(&out, "Where do you want to live... ", town.name, town.id)
		} else if command == tools.AsLowerCaseString(town.name) {
			out.WriteString("So do you want to live in " + town.name + ".. are you sure?")
			p.manager.townID = town.id
			p.manager.state[13], p.manager.state[14] = false, true
		}
	})
	if out.Len() == 0 && !list {
		return "I don't understand where you would like to live... could you please repeat it?"
	}
	return out.String()
}

const accountChooseAnotherName = "That name is not allowed, please choose another name."

func (p *Player) accountCreationNameBlocked(name string) bool {
	opts := p.g.cfg().AutoLoot()
	name = strings.ToLower(name)
	for _, forbidden := range opts.ForbiddenNames {
		if strings.Contains(name, forbidden) {
			return true
		}
	}
	if opts.RejectMonsterNames && p.g.Monsters != nil {
		for monster := range p.g.Monsters.All() {
			if strings.EqualFold(monster.Name, name) || strings.EqualFold(monster.RegisteredName, name) {
				return true
			}
		}
	}
	return false
}

func (p *Player) accountCreateCharacter(choseTown bool) string {
	m, g := &p.manager, p.g
	s := &m.state
	if p.accountCreationNameBlocked(m.pending) {
		clear(s[7:])
		s[6] = true
		return accountChooseAnotherName
	}
	if _, exists := g.Directory.PlayerExistsByName(m.pending, true, true); exists {
		s[6], s[9] = true, false
		return accountNameInUse
	}
	if g.isReservedName(m.pending) {
		s[6], s[9], s[14] = true, false, false
		return reservedCharacterName
	}
	s[1] = true
	if choseTown {
		clear(s[2:15])
	} else {
		clear(s[2:13])
	}
	town := g.Towns.ByID(m.townID)
	gains := func(id uint32) persist.CharacterGains {
		if g.Vocations != nil {
			voc := g.Vocations.Get(id)
			return persist.CharacterGains{Health: voc.Gain[datapack.GainHealth], Mana: voc.Gain[datapack.GainMana], Capacity: voc.GainCap}
		}
		return persist.CharacterGains{}
	}
	if town != nil && g.Directory.CreateCharacter(persist.CharacterCreation{
		AccountID: m.accountID, Name: m.pending, Vocation: int32(m.vocationID), Sex: m.sex,
		TownID: m.townID, Position: town.pos, RookGains: gains(0), VocGains: gains(m.vocationID),
	}) {
		return "Your character has been created."
	}
	return "Your character couldn't be created, please try again."
}

func (p *Player) manageNewAccount(text, command string) (string, bool) {
	m, g := &p.manager, p.g
	s := &m.state
	yes, no := command == "yes", command == "no"
	switch {
	case command == "account" && !s[1]:
		s[1], s[2] = true, true
		return "What would you like your password to be?", false
	case s[2]:
		pass := strings.Trim(text, " ")
		if err := accountPasswordError(pass); err != "" {
			return err, false
		}
		s[2], s[3], m.pending = false, true, pass
		return pass + " is it? 'yes' or 'no'?", false
	case yes && s[3]:
		if !g.cfgBool(config.GenerateAccountNumber) {
			s[3], s[4] = false, true
			return "What would you like your account name to be?", false
		}
		for {
			var name [7]byte
			for i := range name {
				name[i] = byte('0' + g.accountRandRange(2, 9))
			}
			// The lab's GCC evaluates the sprintf arguments right to left.
			if accountDiffRNGEnabled() {
				slices.Reverse(name[:])
			}
			m.accountName = string(name[:])
			if !g.Accounts.AccountNameExists(m.accountName) {
				return p.accountCreateAccount(true)
			}
			if accountDiffRNGConstant() {
				clear(s[1:6])
				return accountCreationFailed, false
			}
		}
	case no && s[3]:
		s[2], s[3] = true, false
		return "What would you like your password to be then?", false
	case s[4]:
		name := strings.Trim(text, " ")
		switch {
		case len(name) < 3:
			return "That account name is too short, at least 3 digits are required. Please select a longer account name.", false
		case len(name) > 25:
			return "That account name is too long, not more than 25 digits are required. Please select a shorter account name.", false
		case !validAccountCredential(name, false):
			return "Your account name contains invalid characters, please choose another one.", false
		case equalFoldASCII(name, m.pending):
			return "Your account name cannot be same as password, please choose another one.", false
		}
		s[4], s[5], m.accountName = false, true, name
		return name + ", are you sure?", false
	case yes && s[5]:
		if g.Accounts.AccountNameExists(m.accountName) {
			s[4], s[5] = true, false
			return "An account with that name already exists, please try another account name.", false
		}
		return p.accountCreateAccount(false)
	case no && s[5]:
		s[4], s[5] = true, false
		return "What else would you like as your account name?", false
	case command == "recover" && !s[6]:
		s[6], s[7] = true, true
		return "What was your account name?", false
	case s[7]:
		id, ok := g.Accounts.GetAccountID(text)
		if !ok {
			s[6], s[7] = false, false
			return "Sorry, but account with such name doesn't exists.", false
		}
		m.accountID, s[7], s[8] = id, false, true
		return "What was your recovery key?", false
	case s[8]:
		s[7], s[8] = false, false
		if g.Accounts.ValidRecoveryKey(m.accountID, text) && text != "0" {
			pass := strconv.Itoa(int(g.accountRandRange(100, 999)))
			if cfg := g.cfg(); cfg != nil {
				pass = cfg.String(config.ServerName) + pass
			}
			if !g.Accounts.SetPassword(m.accountID, pass) {
				s[6] = false
				return "Your password could not be changed, please try again.", false
			}
			return "Correct! Your new password is: " + pass + ".", false
		}
		return "Sorry, but this key doesn't match to account you gave me.", false
	}
	return "Sorry, but I can't understand you, please try to repeat that.", false
}

// maxAccountCreationIPs caps the distinct addresses tracked once the
// per-address creation limit is enabled.
const maxAccountCreationIPs = 65536

// accountCreationNoticeMS spaces the saturation log lines.
const accountCreationNoticeMS = 60 * 1000

type accountCreationLimit struct {
	byIP      map[uint32][]int64
	nextSweep int64
	// oldestLast is a lower bound for the newest creation time of the entry
	// that expires first. It stores a timestamp, not a deadline, so a window
	// changed by a reload is applied to it at the next check.
	oldestLast int64
	saturated  uint64
	noticedAt  int64
	noticed    bool
}

func (l *accountCreationLimit) sweep(now, window int64) {
	cutoff := now - window
	l.oldestLast = math.MaxInt64
	for source, times := range l.byIP {
		last := times[len(times)-1]
		if last <= cutoff {
			delete(l.byIP, source)
		} else {
			l.oldestLast = min(l.oldestLast, last)
		}
	}
	l.nextSweep = now + window
}

// recent returns the live creation times of ip. It reports false when ip is
// new and every slot is held by an address that is still inside its window:
// active history is never evicted, so the caller must refuse the creation.
func (l *accountCreationLimit) recent(ip uint32, now, window int64) ([]int64, bool) {
	if l.byIP == nil {
		l.byIP = make(map[uint32][]int64)
		l.nextSweep = now + window
		l.oldestLast = math.MaxInt64
	}
	if now >= l.nextSweep {
		l.sweep(now, window)
	}
	times, known := l.byIP[ip]
	if !known && len(l.byIP) >= maxAccountCreationIPs {
		if l.oldestLast <= now-window {
			l.sweep(now, window)
		}
		if len(l.byIP) >= maxAccountCreationIPs {
			return nil, false
		}
	}
	cutoff := now - window
	for len(times) > 0 && times[0] <= cutoff {
		times = times[1:]
	}
	return times, true
}

func (l *accountCreationLimit) record(ip uint32, recent []int64, now, window int64) {
	l.byIP[ip] = append(recent, now)
	l.oldestLast = min(l.oldestLast, now)
}

// noteSaturation counts a refusal and reports whether it should be logged.
func (l *accountCreationLimit) noteSaturation(now int64) bool {
	l.saturated++
	if l.noticed && now >= l.noticedAt && now-l.noticedAt < accountCreationNoticeMS {
		return false
	}
	l.noticed, l.noticedAt = true, now
	return true
}

func (p *Player) accountCreateAccount(generated bool) (string, bool) {
	m, g := &p.manager, p.g
	shield := g.cfg().WorldShield()
	var now, window int64
	var recent []int64
	if limit := shield.AccountManagerMaxAccountsPerIP; limit > 0 {
		now, window = g.now(), int64(shield.AccountManagerWindowSeconds)*1000
		var tracked bool
		recent, tracked = g.accountCreations.recent(p.ip, now, window)
		if !tracked && g.accountCreations.noteSaturation(now) {
			g.warn("Account creation tracking is full; new addresses are refused until older entries expire.")
		}
		if !tracked || len(recent) >= int(limit) {
			clear(m.state[1:6])
			return "Too many accounts have been created from your IP address. Please try again later.", false
		}
	}
	id := uint32(g.Accounts.CreateAccount(m.accountName, m.pending))
	clear(m.state[1:6])
	if id == 0 {
		return accountCreationFailed, false
	}
	if shield.AccountManagerMaxAccountsPerIP > 0 {
		g.accountCreations.record(p.ip, recent, now, window)
	}
	m.accountID = id
	reply := "Your account has been created, you may manage it now, but remember your account name: '" +
		m.accountName + "' and password: '" + m.pending + "'!"
	if generated {
		reply += " If the account name is too hard to remember, please note it somewhere."
	}
	return reply, true
}

func nativeAccountRandRange(lo, hi int32) int32 {
	// Keep account draws independent of the game RNG outside the lab.
	return lo + int32(rand.IntN(int(hi-lo+1)))
}

func (g *Game) generateAccountRecoveryKey(mixCase bool) string {
	var key strings.Builder
	allowRepeat := accountDiffRNGConstant()
	for group := 0; group < 4; group++ {
		if group != 0 {
			key.WriteByte('-')
		}
		var lastDigit, lastLetter byte
		for n := 0; n < 4; {
			if (mixCase && g.accountRandRange(0, 2) == 0) || (!mixCase && g.accountRandRange(0, 1) != 0) {
				digit := byte('0' + g.accountRandRange(2, 9))
				if digit == lastDigit && !allowRepeat {
					continue
				}
				lastDigit = digit
				key.WriteByte(digit)
			} else {
				lo, hi := int32('A'), int32('Z')
				if mixCase && g.accountRandRange(0, 1) != 0 {
					lo, hi = 'a', 'z'
				}
				letter := byte(g.accountRandRange(lo, hi))
				if letter == lastLetter && !allowRepeat {
					continue
				}
				lastLetter = letter
				key.WriteByte(letter)
			}
			n++
		}
	}
	return key.String()
}
