package lua

import "testing"

func TestStringFindReportsMissingFrontierClass(t *testing.T) {
	L := NewState()
	t.Cleanup(L.Close)
	if err := L.DoString(`return pcall(string.find, "a", "%fx")`); err != nil {
		t.Fatal(err)
	}
	if got := L.Get(1); got != LFalse {
		t.Fatalf("pcall status = %v, want false", got)
	}
	const want = "<string>:1: missing '[' after '%f' in pattern"
	if got := L.Get(2); got != LString(want) {
		t.Errorf("pcall error = %q, want %q", got, want)
	}
}
