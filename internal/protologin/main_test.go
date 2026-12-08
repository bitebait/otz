// SPDX-License-Identifier: GPL-3.0-or-later

package protologin

import (
	"os"
	"testing"
	"time"
)

// Date text uses the process zone. Windows ignores TZ, and the zone is read
// once, so the tests assign UTC directly.
func TestMain(m *testing.M) {
	time.Local = time.UTC
	os.Exit(m.Run())
}
