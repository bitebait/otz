// SPDX-License-Identifier: GPL-3.0-or-later

package servertest

import (
	"testing"
	"time"
)

// FailureWait reports how long a blocked test may wait before failing.
// The wait stays inside the test deadline so cleanup can run before the
// binary panics. Without a deadline the ceiling is two minutes.
func FailureWait(t *testing.T) time.Duration {
	t.Helper()
	wait := 2 * time.Minute
	if deadline, ok := t.Deadline(); ok {
		remaining := time.Until(deadline)
		// Leave time for cleanup before the test binary panics.
		wait = remaining - min(5*time.Second, remaining/5)
	}
	return wait
}

// Deadline fires when FailureWait elapses. The timer stops when the test ends.
func Deadline(t *testing.T) <-chan time.Time {
	t.Helper()
	timer := time.NewTimer(FailureWait(t))
	t.Cleanup(func() { timer.Stop() })
	return timer.C
}
