// SPDX-License-Identifier: GPL-3.0-or-later

// Statement boundaries follow sqlite3_complete() in SQLite's complete.c.
package db

import "strings"

const (
	tkSemi = iota
	tkWS
	tkOther
	tkExplain
	tkCreate
	tkTemp
	tkTrigger
	tkEnd
)

// State 1 ends a statement. States 5–7 handle CREATE TRIGGER.
var completeTrans = [8][8]uint8{
	/* 0 INVALID */ {1, 0, 2, 3, 4, 2, 2, 2},
	/* 1 START   */ {1, 1, 2, 3, 4, 2, 2, 2},
	/* 2 NORMAL  */ {1, 2, 2, 2, 2, 2, 2, 2},
	/* 3 EXPLAIN */ {1, 3, 3, 2, 4, 2, 2, 2},
	/* 4 CREATE  */ {1, 4, 2, 2, 2, 4, 5, 2},
	/* 5 TRIGGER */ {6, 5, 5, 5, 5, 5, 5, 5},
	/* 6 SEMI    */ {6, 6, 5, 5, 5, 5, 5, 7},
	/* 7 END     */ {1, 7, 5, 5, 5, 5, 5, 5},
}

// sqliteIDChar mirrors SQLite's IdChar() for ASCII and bytes at or above 0x80.
func sqliteIDChar(c byte) bool {
	return c == '_' || c == '$' || c >= 0x80 || (c >= '0' && c <= '9') || (c|0x20 >= 'a' && c|0x20 <= 'z')
}

func foldEq(s, kw string) bool {
	if len(s) != len(kw) {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i]|0x20 != kw[i] { // kw contains only lowercase letters.
			return false
		}
	}
	return true
}

// sqliteFirstStatement ignores leading empty statements and text after the first one.
// It returns false for input that yields a NULL sqlite3_stmt.
func sqliteFirstStatement(sql string) (stmt string, ok bool) {
	start, end, ok := sqliteStatementBounds(sql)
	if !ok {
		return "", false
	}
	return sql[start:end], true
}

// sqliteStatementBounds returns the first statement's range. Its end matches pzTail.
func sqliteStatementBounds(sql string) (start, end int, ok bool) {
	var state uint8
	saw := false
	n := len(sql)
	for i := 0; i < n; i++ {
		var tok int
		switch c := sql[i]; c {
		case ';':
			tok = tkSemi
		case ' ', '\r', '\t', '\n', '\f':
			tok = tkWS
		case '/':
			if i+1 >= n || sql[i+1] != '*' {
				tok = tkOther
				break
			}
			i += 2
			for i < n && !(sql[i] == '*' && i+1 < n && sql[i+1] == '/') {
				i++
			}
			if i >= n {
				return finishStatement(len(sql), start, saw)
			}
			i++
			tok = tkWS
		case '-':
			if i+1 >= n || sql[i+1] != '-' {
				tok = tkOther
				break
			}
			for i < n && sql[i] != '\n' {
				i++
			}
			if i >= n {
				return finishStatement(len(sql), start, saw)
			}
			tok = tkWS
		case '[':
			i++
			for i < n && sql[i] != ']' {
				i++
			}
			if i >= n {
				return finishStatement(len(sql), start, true)
			}
			tok = tkOther
		case '`', '"', '\'':
			q := c
			i++
			for i < n && sql[i] != q {
				i++
			}
			if i >= n {
				return finishStatement(len(sql), start, true)
			}
			tok = tkOther
		default:
			if !sqliteIDChar(c) {
				tok = tkOther
				break
			}
			j := i + 1
			for j < n && sqliteIDChar(sql[j]) {
				j++
			}
			word := sql[i:j]
			tok = tkOther
			switch c | 0x20 {
			case 'c':
				if foldEq(word, "create") {
					tok = tkCreate
				}
			case 't':
				switch {
				case foldEq(word, "trigger"):
					tok = tkTrigger
				case foldEq(word, "temp"), foldEq(word, "temporary"):
					tok = tkTemp
				}
			case 'e':
				switch {
				case foldEq(word, "end"):
					tok = tkEnd
				case foldEq(word, "explain"):
					tok = tkExplain
				}
			}
			i = j - 1
		}
		state = completeTrans[state][tok]
		if tok != tkWS && tok != tkSemi {
			saw = true
		}
		if tok == tkSemi && state == 1 {
			if saw {
				return start, i + 1, true
			}
			start = i + 1
			saw = false
		}
	}
	return finishStatement(len(sql), start, saw)
}

func finishStatement(n, start int, saw bool) (int, int, bool) {
	if !saw {
		return 0, 0, false
	}
	return start, n, true
}

// sqliteParse rewrites backticks outside string literals for SQLite.
func sqliteParse(s string) string {
	if strings.IndexByte(s, '`') < 0 {
		return s
	}
	var out strings.Builder
	start := 0
	inString := false
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if ch == '\'' {
			if inString && i+1 < len(s) && s[i+1] == '\'' {
				i++
				continue
			}
			inString = !inString
		}
		if ch == '`' && !inString {
			if start == 0 {
				out.Grow(len(s))
			}
			out.WriteString(s[start:i])
			out.WriteByte('"')
			start = i + 1
		}
	}
	if start == 0 {
		return s
	}
	out.WriteString(s[start:])
	return out.String()
}
