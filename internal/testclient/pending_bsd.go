//go:build unix && !linux

// SPDX-License-Identifier: GPL-3.0-or-later

package testclient

// BSD FIONREAD reports bytes the kernel has already queued for the socket.
func queuedRequest() uint { return 0x4004667f }
