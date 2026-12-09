// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !linux

package boot

import "io"

func caseFixTerminal(io.Reader, io.Writer) bool { return false }

func findCaseFix(string, string) (caseFix, bool) { return caseFix{}, false }

func missingLuaCasePath(error) (string, bool) { return "", false }
