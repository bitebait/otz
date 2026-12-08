// SPDX-License-Identifier: GPL-3.0-or-later

package server

// CloseReason identifies why a connection close or an aged-output drop was decided.
type CloseReason uint8

// Close reasons recorded by the connection and the game protocol.
const (
	CloseReadTimeout CloseReason = iota
	CloseReadError
	CloseFrameInvalid
	CloseWriteQueueAge
	CloseWriteError
	CloseWriteQueueFull
	ClosePacketRate
	CloseServerStop
	CloseProtocolRejected
	ClosePanic
	CloseRequested
	CloseGameQueueFull
	CloseDecodeInvalid
	CloseSessionRemoved
	CloseLogout
	CloseReloginWindow
	CloseServerDisconnect
	CloseLoginReject
	closeReasonCount
)

type closeProtocol uint8

const (
	closeProtoNone closeProtocol = iota
	closeProtoLogin
	closeProtoGame
	closeProtoStatus
	closeProtoAdmin
	closeProtoManager
	closeProtoCount
)

var closeProtocolName = [...]string{
	closeProtoNone:    "none",
	closeProtoLogin:   "login",
	closeProtoGame:    "game",
	closeProtoStatus:  "status",
	closeProtoAdmin:   "admin",
	closeProtoManager: "manager",
}

var closeReasonName = [...]string{
	CloseReadTimeout:      "read_timeout",
	CloseReadError:        "read_error",
	CloseFrameInvalid:     "frame_invalid",
	CloseWriteQueueAge:    "write_queue_age",
	CloseWriteError:       "write_error",
	CloseWriteQueueFull:   "write_queue_full",
	ClosePacketRate:       "packet_rate",
	CloseServerStop:       "server_stop",
	CloseProtocolRejected: "protocol_rejected",
	ClosePanic:            "panic",
	CloseRequested:        "requested",
	CloseGameQueueFull:    "game_queue_full",
	CloseDecodeInvalid:    "decode_invalid",
	CloseSessionRemoved:   "session_removed",
	CloseLogout:           "logout",
	CloseReloginWindow:    "relogin_window",
	CloseServerDisconnect: "server_disconnect",
	CloseLoginReject:      "login_reject",
}

// The first byte of a connection selects one of these service IDs.
func protocolIndex(id uint8) closeProtocol {
	switch id {
	case 0x01:
		return closeProtoLogin
	case 0x0A:
		return closeProtoGame
	case 0xFF:
		return closeProtoStatus
	case 0xFE:
		return closeProtoAdmin
	case 0xFD:
		return closeProtoManager
	default:
		return closeProtoNone
	}
}

func (c *Conn) rememberProtocol(id uint8) {
	c.serviceID.Store(uint32(id) + 1)
}

func (c *Conn) currentProtocol() closeProtocol {
	raw := c.serviceID.Load()
	if raw == 0 {
		return closeProtoNone
	}
	return protocolIndex(uint8(raw - 1))
}

// The first recorded reason wins. A later generic close must not replace it.
func (c *Conn) recordReason(reason CloseReason) {
	if c == nil || reason >= closeReasonCount {
		return
	}
	c.closeReason.CompareAndSwap(0, uint32(reason)+1)
}

func (c *Conn) countClose(reason CloseReason) {
	if c == nil || c.m == nil || reason >= closeReasonCount {
		return
	}
	c.m.addClose(c.currentProtocol(), reason)
}

// CloseWith records reason and closes. The first reason for this connection wins.
func (c *Conn) CloseWith(reason CloseReason) {
	if c == nil {
		return
	}
	c.recordReason(reason)
	c.Close()
}

func (c *Conn) abortWith(reason CloseReason) {
	c.recordReason(reason)
	c.Abort()
}

// CloseTotal is one protocol and reason total.
type CloseTotal struct {
	Protocol string
	Reason   string
	Total    uint64
}

func (m *Manager) addClose(protocol closeProtocol, reason CloseReason) {
	if m == nil || protocol >= closeProtoCount || reason >= closeReasonCount {
		return
	}
	m.closes[protocol][reason].Add(1)
}

// CloseCount returns the total recorded for protocol and reason.
func (m *Manager) CloseCount(protocol, reason string) uint64 {
	if m == nil {
		return 0
	}
	var foundProto bool
	var proto closeProtocol
	for i, name := range closeProtocolName {
		if name == protocol {
			proto = closeProtocol(i)
			foundProto = true
			break
		}
	}
	if !foundProto {
		return 0
	}
	for i, name := range closeReasonName {
		if name == reason {
			return m.closes[proto][CloseReason(i)].Load()
		}
	}
	return 0
}

// CloseTotals returns the non-zero protocol and reason totals in stable order.
func (m *Manager) CloseTotals() []CloseTotal {
	if m == nil {
		return nil
	}
	var out []CloseTotal
	for proto := closeProtocol(0); proto < closeProtoCount; proto++ {
		for reason := CloseReason(0); reason < closeReasonCount; reason++ {
			total := m.closes[proto][reason].Load()
			if total == 0 {
				continue
			}
			out = append(out, CloseTotal{
				Protocol: closeProtocolName[proto],
				Reason:   closeReasonName[reason],
				Total:    total,
			})
		}
	}
	return out
}
