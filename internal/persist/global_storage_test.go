// SPDX-License-Identifier: GPL-3.0-or-later

package persist

import "testing"

func TestLoadGlobalStorageUnknownKeyType(t *testing.T) {
	s := &store{}
	if got, ok := s.LoadGlobalStorage(); ok || got != nil {
		t.Fatalf("load with unknown key type: values=%v, ok=%t", got, ok)
	}
}
