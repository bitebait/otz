// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !unix

package main

import (
	"os"
	"testing"
)

func TestMain(m *testing.M) {
	os.Exit(m.Run())
}
