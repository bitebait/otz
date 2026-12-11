// SPDX-License-Identifier: GPL-3.0-or-later

package db

// changesSessionState reports whether a MySQL statement can leave per-connection
// state (SET sql_mode, SET NAMES, USE) behind. The pool cannot tell that a
// connection drifted, so such a connection is closed instead of reused.
func changesSessionState(q string) bool {
	i, n := 0, len(q)
	for i < n {
		switch c := q[i]; {
		case c <= ' ':
			i++
		case c == '#':
			i = lineEnd(q, i)
		case c == '-' && i+2 < n && q[i+1] == '-' && q[i+2] <= ' ':
			i = lineEnd(q, i)
		case c == '/' && i+1 < n && q[i+1] == '*':
			if executableComment(q[i+2:]) {
				return true
			}
			end := indexComment(q, i+2)
			if end < 0 {
				return false
			}
			i = end + 2
		default:
			return startsWithWord(q[i:], "SET") || startsWithWord(q[i:], "USE")
		}
	}
	return false
}

func lineEnd(q string, i int) int {
	for i < len(q) && q[i] != '\n' {
		i++
	}
	return i
}

func indexComment(q string, from int) int {
	for i := from; i+1 < len(q); i++ {
		if q[i] == '*' && q[i+1] == '/' {
			return i
		}
	}
	return -1
}

// executableComment matches the /*! and /*M! forms whose body the server runs.
func executableComment(body string) bool {
	return len(body) > 0 && (body[0] == '!' || (body[0] == 'M' && len(body) > 1 && body[1] == '!'))
}

func startsWithWord(s, word string) bool {
	if len(s) < len(word) {
		return false
	}
	for i := 0; i < len(word); i++ {
		if s[i]&^0x20 != word[i] {
			return false
		}
	}
	if len(s) == len(word) {
		return true
	}
	c := s[len(word)]
	return !(c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_' || c == '$' || c >= 0x80)
}
