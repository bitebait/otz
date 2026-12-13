//go:build !linux

// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"errors"
	"fmt"
	"net"
)

var errAdmissionUnsupported = errors.New("admission control socket is supported only on linux")

func (m *Manager) enableAdmissionControl(string, AdmissionGate) error {
	return fmt.Errorf("%w", errAdmissionUnsupported)
}

func bindOwnedSocket(string, AdmissionClass) (*boundSocket, error) {
	return nil, fmt.Errorf("%w", errAdmissionUnsupported)
}

func removeOwnedSocket(string, uint64) {}

func allowPeerOS(net.Conn) bool { return false }
