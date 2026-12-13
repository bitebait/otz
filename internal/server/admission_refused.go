// SPDX-License-Identifier: GPL-3.0-or-later

package server

// Capacity refusals recorded outside the game queue.
// Shutdown closes the socket for a different reason and does not increment these.
const (
	admissionRefusedPerIP admissionRefusedReason = iota
	admissionRefusedMaxConns
	admissionRefusedCount
)

type admissionRefusedReason uint8

// AdmissionRefusals reports sockets closed by the per-address ceiling and the process ceiling.
// The increment does not allocate. A shutdown does not add to either total.
func (m *Manager) AdmissionRefusals() (perIP, maxConns uint64) {
	if m == nil {
		return 0, 0
	}
	return m.admissionRefused[admissionRefusedPerIP].Load(), m.admissionRefused[admissionRefusedMaxConns].Load()
}
