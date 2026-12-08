//go:build !linux

// SPDX-License-Identifier: GPL-3.0-or-later

package server

import "net"

func socketBurstWriter(net.Conn) func([]byte) (int, error) { return nil }
