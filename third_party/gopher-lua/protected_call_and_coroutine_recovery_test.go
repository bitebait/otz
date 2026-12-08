package lua

import (
	"context"
	"testing"
)

func TestPCallUnwindsUpvaluesAfterError(t *testing.T) {
	for _, tc := range []struct {
		name    string
		handler string
		want    string
	}{
		{"without handler", "", "call failed"},
		{"with handler", "handle", "handled: call failed"},
		{"panicking handler", "failHandler", "handler failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			L := NewState()
			defer L.Close()
			L.SetGlobal("panicGo", L.NewFunction(func(L *LState) int {
				panic(L.CheckString(1))
			}))
			if err := L.DoString(`
				function fail()
					local value = "call"
					saved = function() return value end
					panicGo("call failed")
				end
				function handle(err) return "handled: " .. err end
				function failHandler()
					local value = "handler"
					savedHandler = function() return value end
					panicGo("handler failed")
				end
			`); err != nil {
				t.Fatal(err)
			}

			handler, _ := L.GetGlobal(tc.handler).(*LFunction)
			L.Push(LString("sentinel"))
			L.Push(L.GetGlobal("fail"))
			err := L.PCall(0, 0, handler)
			if apiErr, ok := err.(*ApiError); !ok || apiErr.Object != LString(tc.want) {
				t.Fatalf("PCall error = %v, want %q", err, tc.want)
			}
			if L.GetTop() != 1 || L.Get(1) != LString("sentinel") || L.hasErrorFunc || L.uvcache != nil {
				t.Fatal("PCall did not restore the caller state")
			}
			if err := L.DoString(`
				assert(saved() == "call")
				assert(not savedHandler or savedHandler() == "handler")
			`); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestResumeErrorClearsThreadState(t *testing.T) {
	L := NewState()
	defer L.Close()
	L.SetContext(context.Background())
	L.SetGlobal("panicGo", L.NewFunction(func(*LState) int { panic("resume failed") }))
	if err := L.DoString(`
		function fail()
			local value = "resume"
			saved = function() return value end
			coroutine.yield()
			panicGo()
		end
	`); err != nil {
		t.Fatal(err)
	}

	thread, cancel := L.NewThread()
	defer cancel()
	fn := L.GetGlobal("fail").(*LFunction)
	if state, err, _ := L.Resume(thread, fn); state != ResumeYield || err != nil {
		t.Fatalf("first Resume = %v, %v", state, err)
	}
	if state, err, _ := L.Resume(thread, fn); state != ResumeError || err == nil || err.Error() != "resume failed" {
		t.Fatalf("second Resume = %v, %v", state, err)
	}
	if state, err, _ := L.Resume(thread, fn); state != ResumeError || err == nil || err.Error() != "can not resume a dead thread" {
		t.Fatalf("third Resume = %v, %v", state, err)
	}
	if L.G.CurrentThread != L || thread.Parent != nil || !thread.Dead || thread.Context().Err() != context.Canceled {
		t.Fatal("failed coroutine did not restore its parent and cancel its context")
	}
	if thread.currentFrame != nil || !thread.stack.IsEmpty() || thread.GetTop() != 0 || thread.uvcache != nil {
		t.Fatal("failed coroutine retained its execution state")
	}
	if err := L.DoString(`assert(saved() == "resume")`); err != nil {
		t.Fatal(err)
	}
}
