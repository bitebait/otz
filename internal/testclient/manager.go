// SPDX-License-Identifier: GPL-3.0-or-later

package testclient

import "time"

// Manager uses 0xFD frames without checksum or XTEA.
type Manager struct{ w *wire }

// DialManager opens a manager session and sends the 0xFD handshake.
func DialManager(addr string, timeout time.Duration) (*Manager, error) {
	w, err := dial(addr, timeout)
	if err != nil {
		return nil, err
	}
	w.sum = false
	if err := w.writePlain([]byte{0xFD}); err != nil {
		w.Close()
		return nil, err
	}
	return &Manager{w: w}, nil
}

// Close closes the manager socket.
func (m *Manager) Close() error { return m.w.Close() }

// Recv reads the next plain manager frame.
func (m *Manager) Recv() ([]byte, error) { return m.w.readFrame() }

// Raw writes one plain manager frame.
func (m *Manager) Raw(b ...byte) error { return m.w.writePlain(b) }

// Login sends the manager credential.
func (m *Manager) Login(credential string) error {
	return m.Raw(append([]byte{1}, str(credential)...)...)
}
