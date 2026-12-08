// SPDX-License-Identifier: GPL-3.0-or-later

//go:build stress

package boot

import (
	"testing"
	"time"
)

func TestBootMeasuresSlowScriptsAndTasks(t *testing.T) {
	testBootMetricsLifecycle(t, func() { time.Sleep(3 * time.Millisecond) }, true)
}
