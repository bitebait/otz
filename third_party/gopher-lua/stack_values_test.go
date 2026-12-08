package lua

import "testing"

func TestVisitStackValues(t *testing.T) {
	L := NewState()
	defer L.Close()
	if err := L.DoString(`
		local function inner(named, ...)
			coroutine.yield()
			return named, ...
		end
		local function tail(...)
			return inner(...)
		end
		pending = coroutine.create(function(named, ...)
			local a, b = tail("inner named", "inner vararg")
			return named, (...), a, b
		end)
	`); err != nil {
		t.Fatal(err)
	}
	thread := L.GetGlobal("pending").(*LState)
	entries := 0
	thread.VisitStackValues(func(value LValue) {
		if _, ok := value.(*LFunction); ok {
			entries++
		}
	})
	if entries != 1 {
		t.Fatalf("unstarted coroutine has %d entry functions, want one", entries)
	}
	if err := L.DoString(`assert(coroutine.resume(pending, "outer named", "outer vararg"))`); err != nil {
		t.Fatal(err)
	}

	seen := make(map[LString]bool)
	thread.VisitStackValues(func(value LValue) {
		if str, ok := value.(LString); ok {
			seen[str] = true
		}
	})
	for _, want := range []LString{"outer named", "outer vararg", "inner named", "inner vararg"} {
		if !seen[want] {
			t.Errorf("did not visit %q", want)
		}
	}
	if err := L.DoString(`
		local ok, outerNamed, outerVararg, innerNamed, innerVararg = coroutine.resume(pending)
		assert(ok and outerNamed == "outer named" and outerVararg == "outer vararg")
		assert(innerNamed == "inner named" and innerVararg == "inner vararg")
	`); err != nil {
		t.Fatal(err)
	}
	thread.VisitStackValues(func(value LValue) {
		t.Errorf("completed coroutine exposed stale value %v", value)
	})
}
