// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"math"
	"reflect"
	"regexp"
	"strings"
)

type admissionImpact uint8

const (
	admissionIgnored admissionImpact = iota
	admissionGlobal
	admissionAccount
)

const (
	admissionIdentifier = "(?:[a-z_][a-z0-9_]*|`[a-z_][a-z0-9_]*`)"
	admissionQuoted     = `'(?:''|[^'])*'|"(?:""|[^"])*"`
)

var (
	admissionWriteHead  = regexp.MustCompile(`(?i)^(insert(?:\s+into)?|replace(?:\s+into)?|update|delete\s+from)\s+(` + admissionIdentifier + `)(\s|\(|$)`)
	admissionInsert     = regexp.MustCompile(`(?i)^(?:\(|(?:values?|select|set|default|with)\b)`)
	admissionDelete     = regexp.MustCompile(`(?i)^(?:where|order\s+by|limit|returning)\b`)
	admissionSet        = regexp.MustCompile(`(?i)^(` + admissionIdentifier + `)\s*=\s*`)
	admissionValueToken = regexp.MustCompile(`(?i)` + admissionQuoted + "|`(?:``|[^`])*`|[(),?;'\"`:@$]|" + `\b(?:where|order\s+by|limit|returning)\b`)
	admissionAccountAt  = regexp.MustCompile("(?i)^where\\s+(?:id|`id`)\\s*=\\s*\\?(?:\\s+limit\\s+1)?$")
	admissionSeparator  = regexp.MustCompile(admissionQuoted + "|`(?:``|[^`])*`|[;'\"`]")
)

func admissionTarget(q string, args ...any) (admissionImpact, uint32) {
	q = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(q), ";"))
	if strings.Contains(q, "/*") || admissionMultipleStatements(q) {
		return admissionGlobal, 0
	}
	if len(q) > 6 && strings.EqualFold(q[:6], "SELECT") && strings.ContainsRune(" \t\r\n\f(", rune(q[6])) {
		return admissionIgnored, 0
	}
	head := admissionWriteHead.FindStringSubmatchIndex(q)
	if head == nil {
		return admissionGlobal, 0
	}
	verb := strings.ToLower(q[head[2]:head[3]])
	table := strings.ToLower(strings.Trim(q[head[4]:head[5]], "`"))
	tail := strings.TrimSpace(q[head[5]:])
	switch {
	case verb == "update":
		if len(tail) <= 3 || !strings.EqualFold(tail[:3], "set") || !strings.ContainsRune(" \t\r\n\f", rune(tail[3])) {
			return admissionGlobal, 0
		}
	case strings.HasPrefix(verb, "delete"):
		if tail != "" && !admissionDelete.MatchString(tail) {
			return admissionGlobal, 0
		}
	case !admissionInsert.MatchString(tail):
		return admissionGlobal, 0
	}
	switch table {
	case "accounts", "players":
		if verb == "update" {
			return admissionUpdateTarget(table, strings.TrimSpace(tail[3:]), args)
		}
		return admissionGlobal, 0
	case "bans", "guilds", "guild_ranks", "guild_invites", "guild_wars",
		"account_viplist", "player_viplist", "player_skills", "player_spells", "player_items",
		"player_depotitems", "player_storage":
		return admissionGlobal, 0
	default:
		return admissionIgnored, 0
	}
}

func admissionMultipleStatements(q string) bool {
	if !strings.Contains(q, ";") {
		return false
	}
	if strings.ContainsAny(q, `\[#`) || strings.Contains(q, "--") {
		// Keep dialect-specific quoting and comments out of the statement scan.
		return true
	}
	for {
		loc := admissionSeparator.FindStringIndex(q)
		if loc == nil {
			return false
		}
		if loc[1]-loc[0] == 1 {
			return true
		}
		q = q[loc[1]:]
	}
}

func admissionUpdateTarget(table, fields string, args []any) (admissionImpact, uint32) {
	if strings.ContainsAny(fields, `\[#`) || strings.Contains(fields, "--") {
		return admissionGlobal, 0
	}
	ignored, changesID, params := true, false, 0
	for {
		assignment := admissionSet.FindStringSubmatchIndex(fields)
		if assignment == nil {
			return admissionGlobal, 0
		}
		column := strings.ToLower(strings.Trim(fields[assignment[2]:assignment[3]], "`"))
		changesID = changesID || column == "id"
		if table == "accounts" {
			ignored = ignored && (column == "password" || column == "salt")
		} else {
			ignored = ignored && (column == "online" || column == "lastlogin" || column == "lastip")
		}
		var count int
		var ok bool
		fields, count, ok = admissionAssignmentTail(fields[assignment[1]:])
		if !ok {
			return admissionGlobal, 0
		}
		params += count
		if !strings.HasPrefix(fields, ",") {
			break
		}
		fields = strings.TrimSpace(fields[1:])
	}
	if ignored {
		return admissionIgnored, 0
	}
	if table == "accounts" && !changesID && len(args) == params+1 && admissionAccountAt.MatchString(fields) {
		if id, ok := admissionAccountID(args[params]); ok {
			return admissionAccount, id
		}
	}
	return admissionGlobal, 0
}

func admissionAssignmentTail(value string) (string, int, bool) {
	depth, params := 0, 0
	for rest := value; ; {
		loc := admissionValueToken.FindStringIndex(rest)
		if loc == nil {
			return "", params, depth == 0 && strings.TrimSpace(value) != ""
		}
		tail := rest[loc[0]:]
		token := rest[loc[0]:loc[1]]
		rest = rest[loc[1]:]
		switch token {
		case "(":
			depth++
		case ")":
			depth--
			if depth < 0 {
				return "", 0, false
			}
		case "?":
			if len(rest) != 0 && rest[0] >= '0' && rest[0] <= '9' {
				return "", 0, false
			}
			params++
		case "'", "\"", "`", ";", ":", "@", "$":
			return "", 0, false
		default:
			if depth == 0 && !strings.ContainsRune("'\"`", rune(token[0])) {
				return tail, params, strings.TrimSpace(value[:len(value)-len(tail)]) != ""
			}
		}
	}
}

func admissionAccountID(arg any) (uint32, bool) {
	value := reflect.ValueOf(arg)
	if !value.IsValid() || value.Type().PkgPath() != "" {
		return 0, false
	}
	var id uint64
	switch {
	case value.CanUint():
		id = value.Uint()
	case value.CanInt():
		id = uint64(value.Int())
	default:
		return 0, false
	}
	return uint32(id), id <= math.MaxUint32
}
