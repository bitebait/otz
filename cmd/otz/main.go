// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"io"
	"os"

	"github.com/bitebait/otz/internal/boot"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout))
}

func run(args []string, stdin io.Reader, stdout io.Writer) int {
	return boot.MainWithAfterStartupGC(args, stdin, stdout, newStartupGC().tune)
}
