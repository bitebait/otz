package pm

import "testing"

func TestFindRejectsFrontierWithoutClass(t *testing.T) {
	_, err := Find("%fx", []byte("a"), 0, 1)
	patternErr, ok := err.(*Error)
	if !ok {
		t.Fatalf("Find error = %T (%v), want *Error", err, err)
	}
	const want = "missing '[' after '%f' in pattern"
	if got := patternErr.Error(); got != want {
		t.Errorf("Find error = %q, want %q", got, want)
	}
}
