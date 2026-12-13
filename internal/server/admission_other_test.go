//go:build !linux

// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestAdmission_RefusesControlSocket(t *testing.T) {
	m := NewManager(Options{})
	err := m.EnableAdmissionControl(filepath.Join(t.TempDir(), "control.sock"), newFence("boot"))
	if !errors.Is(err, errAdmissionUnsupported) {
		t.Fatalf("err %v", err)
	}
	if m.admission() != nil {
		t.Fatal("fence enabled")
	}
}
