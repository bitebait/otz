// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"sync"
	"time"

	"github.com/bitebait/otz/internal/textlog"
)

const (
	// One address can emit each distinct failure text once per window.
	rsaWarnQuiet = time.Minute
	// Bound the table. A new address may replace one existing entry.
	rsaWarnMaxIP = 4096
	// RSA decryption reports a handful of texts. A new text replaces the oldest.
	rsaWarnTexts = 4
)

// rsaWarnGate suppresses repeated RSA warnings. The map stays nil until the
// first failure, so a successful decrypt never allocates one.
type rsaWarnGate struct {
	mu   sync.Mutex
	byIP map[uint32]*rsaWarnIP
}

type rsaWarnIP struct {
	n    int
	hits [rsaWarnTexts]rsaWarnHit
}

type rsaWarnHit struct {
	text    string
	last    time.Time
	skipped uint32
}

// ReportRSADecryptFailure writes the RSA warning unless this address already
// produced the same text inside the quiet window. The first text is always
// written. Callers must use this only after decryption fails.
func (m *Manager) ReportRSADecryptFailure(log *textlog.Logger, ip uint32, err error) {
	if err == nil || log == nil {
		return
	}
	text := err.Error()
	emit, skipped := true, uint32(0)
	if m != nil && ip != 0 {
		emit, skipped = m.allowRSAWarning(ip, text)
	}
	if !emit {
		return
	}
	note := ""
	if ip != 0 {
		note = " (IP: " + IPString(ip) + ")"
	}
	if skipped == 0 {
		log.Printf("[Warning - Protocol::RSA_decrypt] %s%s\n", text, note)
		return
	}
	log.Printf("[Warning - Protocol::RSA_decrypt] %s%s (%d similar warnings suppressed)\n", text, note, skipped)
}

func (m *Manager) allowRSAWarning(ip uint32, text string) (bool, uint32) {
	at := time.Now()
	if m.now != nil {
		at = m.now()
	}
	m.rsaWarn.mu.Lock()
	defer m.rsaWarn.mu.Unlock()
	if m.rsaWarn.byIP == nil {
		m.rsaWarn.byIP = make(map[uint32]*rsaWarnIP)
	}
	st := m.rsaWarn.byIP[ip]
	if st == nil {
		if len(m.rsaWarn.byIP) >= rsaWarnMaxIP {
			for old := range m.rsaWarn.byIP {
				delete(m.rsaWarn.byIP, old)
				break
			}
		}
		st = &rsaWarnIP{}
		m.rsaWarn.byIP[ip] = st
	}
	for i := 0; i < st.n; i++ {
		hit := &st.hits[i]
		if hit.text != text {
			continue
		}
		if at.Sub(hit.last) < rsaWarnQuiet {
			if hit.skipped < ^uint32(0) {
				hit.skipped++
			}
			return false, 0
		}
		skipped := hit.skipped
		hit.skipped = 0
		hit.last = at
		return true, skipped
	}
	if st.n >= len(st.hits) {
		oldest := 0
		for i := 1; i < st.n; i++ {
			if st.hits[i].last.Before(st.hits[oldest].last) {
				oldest = i
			}
		}
		st.hits[oldest] = st.hits[st.n-1]
		st.n--
	}
	st.hits[st.n] = rsaWarnHit{text: text, last: at}
	st.n++
	return true, 0
}
