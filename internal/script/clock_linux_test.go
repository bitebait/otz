// SPDX-License-Identifier: GPL-3.0-or-later

//go:build stress

package script

import (
	"io"
	"syscall"
	"testing"
	"time"

	lua "github.com/yuin/gopher-lua"

	"github.com/bitebait/otz/internal/luavm"
)

func TestOSClockReturnsNonNegativeCPUSeconds(t *testing.T) {
	d := &Deps{Stack: luavm.NewEnvStack(io.Discard)}
	NewScriptRuntime(d)
	in := d.newInterface("CPU clock")
	if !in.InitState() {
		t.Fatal("VM initialization")
	}
	defer in.CloseState()

	L := in.State()
	clock := L.GetField(L.GetGlobal("os"), "clock")
	luaTime := func() time.Duration {
		t.Helper()
		if err := L.CallByParam(lua.P{Fn: clock, NRet: 1, Protect: true}); err != nil {
			t.Fatal(err)
		}
		n, ok := L.Get(-1).(lua.LNumber)
		L.Pop(1)
		if !ok || n < 0 {
			t.Fatalf("os.clock should return nonnegative CPU seconds, got %v", n)
		}
		return time.Duration(float64(n) * float64(time.Second))
	}
	cpuTime := func() time.Duration {
		t.Helper()
		var usage syscall.Rusage
		if err := syscall.Getrusage(syscall.RUSAGE_SELF, &usage); err != nil {
			t.Fatal(err)
		}
		return time.Duration(usage.Utime.Nano() + usage.Stime.Nano())
	}
	measure := func(name string, work func()) (elapsed, cpu, vm time.Duration) {
		before, beforeCPU, beforeLua := time.Now(), cpuTime(), luaTime()
		work()
		vm, cpu, elapsed = luaTime()-beforeLua, cpuTime()-beforeCPU, time.Since(before)
		t.Logf("%s: Lua %.6f s, elapsed %.6f s, CPU %.6f s", name, vm.Seconds(), elapsed.Seconds(), cpu.Seconds())
		return
	}

	const idleWait = 300 * time.Millisecond
	elapsed, cpu, vm := measure("idle", func() { time.Sleep(idleWait) })
	const tolerance = 5 * time.Millisecond
	if elapsed < idleWait || cpu >= elapsed/2 || vm < 0 || vm < cpu-tolerance || vm > cpu+tolerance {
		t.Errorf("idle: Lua=%s, CPU=%s, elapsed=%s", vm, cpu, elapsed)
	}

	const busyCPU = 80 * time.Millisecond
	_, cpu, vm = measure("workload", func() {
		until := cpuTime() + busyCPU
		for cpuTime() < until {
		}
	})
	if cpu < busyCPU || vm < cpu-tolerance || vm > cpu+tolerance {
		t.Errorf("workload: Lua=%s, CPU=%s", vm, cpu)
	}
}
