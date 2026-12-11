// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"math"
	"net"
	"net/netip"
	"strconv"
	"time"
)

// Limits is the login-attempt policy. A zero LoginTries disables blocking.
type Limits struct {
	LoginTries             int           // Zero disables login blocking.
	RetryTimeout           time.Duration // retryTimeout defaults to 30 s.
	LoginTimeout           time.Duration // loginTimeout defaults to 5 s.
	LoginBlockSameProtocol bool
}

// DefaultLimits allows three attempts, waits 30s before another burst, and groups attempts inside 5s.
func DefaultLimits() Limits {
	return Limits{LoginTries: 3, RetryTimeout: 30 * time.Second, LoginTimeout: 5 * time.Second}
}

const (
	connectWindow    = time.Second // Connection count window in ms.
	connectMax       = 10
	connectBlockTime = 10 * time.Second // Block duration in ms.
)

const (
	purgeEvery        = 10 * time.Minute
	fullSweepEvery    = time.Minute // Forced purge and warning spacing while the connect table is full.
	connectPurgeAge   = time.Hour
	maxLoginIPs       = 1 << 16
	maxConnectIPs     = 1 << 16
	maxConfigLoginAge = time.Duration(math.MaxInt32/1000) * time.Second
)

type loginBlock struct {
	lastLogin         int64 // Unix seconds, as in time(NULL).
	blockStart        int64
	lastProtocol      int32
	loginsAmount      int32
	blockAttempts     int32
	blockSameProtocol bool
}

func (b *loginBlock) withinTimeout(now int64, timeout time.Duration) bool {
	return now < b.lastLogin+int64(timeout/time.Second)
}

type connectBlock struct {
	count     uint32
	startTime int64 // ms
	blockTime int64 // ms
}

// SetLimits replaces the static policy. A LimitsFunc still wins on the next check.
func (m *Manager) SetLimits(l Limits) {
	m.limMu.Lock()
	m.limits = l
	m.limMu.Unlock()
}

// Read live configuration and inspect the address history under the same lock.
func (m *Manager) limitsLocked() Limits {
	if f := m.opts.LimitsFunc; f != nil {
		return f()
	}
	return m.limits
}

// IsDisabled reports whether this IP must be refused for the protocol. A zero IP or a zero try limit never blocks.
func (m *Manager) IsDisabled(clientIP uint32, protocolID int32) bool {
	m.limMu.Lock()
	defer m.limMu.Unlock()
	lim := m.limitsLocked()
	if lim.LoginTries == 0 || clientIP == 0 {
		return false
	}
	it, ok := m.logins[clientIP]
	if !ok || it.blockSameProtocol != lim.LoginBlockSameProtocol {
		return false
	}
	if lim.LoginBlockSameProtocol {
		return it.blockedAllProtocols(m.now().Unix(), lim)
	}
	return it.lastProtocol != protocolID && int(it.loginsAmount) > lim.LoginTries &&
		it.withinTimeout(m.now().Unix(), lim.LoginTimeout)
}

// AddAttempt records one login result for the IP. A zero IP is ignored, and at capacity an active entry may be evicted.
func (m *Manager) AddAttempt(clientIP uint32, protocolID int32, success bool) {
	if clientIP == 0 {
		return
	}
	m.limMu.Lock()
	defer m.limMu.Unlock()
	lim := m.limitsLocked()
	at := m.now()
	m.purgeLocked(at, lim)
	it, ok := m.logins[clientIP]
	if !ok {
		// At capacity, a new IP may evict an active entry.
		if len(m.logins) >= maxLoginIPs {
			for ip := range m.logins {
				delete(m.logins, ip)
				break
			}
		}
		it = &loginBlock{}
		m.logins[clientIP] = it
	}
	if it.blockSameProtocol != lim.LoginBlockSameProtocol {
		*it = loginBlock{blockSameProtocol: lim.LoginBlockSameProtocol}
	}
	now := at.Unix()
	if lim.LoginBlockSameProtocol {
		it.recordOptInAttempt(now, success, lim)
		return
	}
	if int(it.loginsAmount) > lim.LoginTries {
		it.loginsAmount = 0
	}
	if !success || it.withinTimeout(now, lim.RetryTimeout) {
		it.loginsAmount++
	} else {
		it.loginsAmount = 0
	}
	it.lastLogin = now
	it.lastProtocol = protocolID
}

func (b *loginBlock) blockedAllProtocols(now int64, lim Limits) bool {
	return lim.LoginTries != 0 && b.blockAttempts > 0 && int(b.blockAttempts) > lim.LoginTries &&
		now < b.blockStart+int64(lim.LoginTimeout/time.Second)
}

func (b *loginBlock) recordOptInAttempt(now int64, success bool, lim Limits) {
	blocked := b.blockedAllProtocols(now, lim)
	if success || !b.withinTimeout(now, lim.RetryTimeout) {
		b.loginsAmount = 0
	}
	if !success && b.loginsAmount < math.MaxInt32 {
		b.loginsAmount++
	}
	b.lastLogin = now
	// In-flight results update the streak without changing an active block's window.
	if blocked {
		b.blockAttempts = max(b.blockAttempts, b.loginsAmount)
		return
	}
	b.blockStart = now
	b.blockAttempts = b.loginsAmount
}

func (m *Manager) acceptConnection(clientIP uint32) bool {
	if clientIP == 0 {
		return false
	}
	ok, suppressed := m.acceptConnectionLocked(clientIP)
	if suppressed >= 0 {
		m.log.Printf("[Warning - Manager::acceptConnection] The connection table is full (%d addresses): connections from new addresses are refused until old entries expire (%d refused since the last warning).\n", maxConnectIPs, suppressed)
	}
	return ok
}

// acceptConnectionLocked decides one connection. A non-negative second result
// asks the caller to log the full-table warning, which must happen outside limMu.
func (m *Manager) acceptConnectionLocked(clientIP uint32) (bool, int) {
	m.limMu.Lock()
	defer m.limMu.Unlock()
	at := m.now()
	now := at.UnixMilli()
	it, ok := m.connects[clientIP]
	if !ok {
		if at.Sub(m.lastPurge) >= purgeEvery {
			m.purgeLocked(at, m.limitsLocked())
		}
		// A full table refuses new addresses instead of evicting tracked ones,
		// which would let a flood of sources reset any address's block. The
		// extra purge keeps the refusal from outliving the purge age by more
		// than fullSweepEvery.
		if len(m.connects) >= maxConnectIPs && at.Sub(m.lastConnectSweep) >= fullSweepEvery {
			m.sweepConnectsLocked(at)
		}
		if len(m.connects) >= maxConnectIPs {
			m.fullRefused++
			if at.Sub(m.fullNoticeAt) < fullSweepEvery {
				return false, -1
			}
			suppressed := int(m.fullRefused - 1)
			m.fullNoticeAt, m.fullRefused = at, 0
			return false, suppressed
		}
		m.connects[clientIP] = &connectBlock{startTime: now, count: 1}
		return true, -1
	}
	it.count++
	if it.blockTime > now {
		return false, -1
	}
	if now-it.startTime > connectWindow.Milliseconds() {
		tmp := it.count
		it.startTime = now
		it.count, it.blockTime = 0, 0
		if tmp > connectMax {
			it.blockTime = now + connectBlockTime.Milliseconds()
			return false, -1
		}
	}
	return true, -1
}

// Keep enough history to cover a reload of any int32 millisecond timeout or a longer Go duration.
func (m *Manager) purgeLocked(now time.Time, lim Limits) {
	if now.Sub(m.lastPurge) < purgeEvery {
		return
	}
	m.lastPurge = now
	loginAge := max(maxConfigLoginAge, lim.RetryTimeout, lim.LoginTimeout) / time.Second
	for ip, it := range m.logins {
		if now.Unix()-it.lastLogin >= int64(loginAge) {
			delete(m.logins, ip)
		}
	}
	m.sweepConnectsLocked(now)
}

func (m *Manager) sweepConnectsLocked(now time.Time) {
	m.lastConnectSweep = now
	ms := now.UnixMilli()
	for ip, it := range m.connects {
		// A high count only re-arms a short block on the next connection.
		// After an hour of silence that residue is dropped. An unexpired
		// block stays until blockTime; live blocks are not evicted.
		if ms-it.startTime > connectPurgeAge.Milliseconds() && it.blockTime <= ms {
			delete(m.connects, ip)
		}
	}
}

// Encode the first IPv4 octet in the least significant byte. Zero means non-IPv4.
func ipToUint32(ip net.IP) uint32 {
	addr, _ := netip.AddrFromSlice(ip)
	return addrToUint32(addr.Unmap())
}

func addrToUint32(addr netip.Addr) uint32 {
	if !addr.Is4() {
		return 0
	}
	v4 := addr.As4()
	return uint32(v4[0]) | uint32(v4[1])<<8 | uint32(v4[2])<<16 | uint32(v4[3])<<24
}

type packetBucket struct {
	credit int64
	last   time.Time
}

func (b *packetBucket) take(rate int32, now time.Time) bool {
	// Nanosecond credits preserve fractional packets without rounding on each frame.
	const packet = int64(time.Second)
	capacity := int64(rate) * packet
	if elapsed := now.Sub(b.last); elapsed > 0 {
		b.credit = min(capacity, b.credit+int64(min(elapsed, time.Second))*int64(rate))
		b.last = now
	}
	if b.credit < packet {
		return false
	}
	b.credit -= packet
	return true
}

// IPString formats the little-endian IPv4 word, with the first octet in the low byte.
func IPString(ip uint32) string {
	return strconv.Itoa(int(ip&0xFF)) + "." + strconv.Itoa(int(ip>>8&0xFF)) + "." +
		strconv.Itoa(int(ip>>16&0xFF)) + "." + strconv.Itoa(int(ip>>24))
}
