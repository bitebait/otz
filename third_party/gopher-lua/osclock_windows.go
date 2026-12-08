package lua

import "syscall"

func processCPUSeconds() (float64, error) {
	process, err := syscall.GetCurrentProcess()
	if err != nil {
		return 0, err
	}
	var creation, exit, kernel, user syscall.Filetime
	if err := syscall.GetProcessTimes(process, &creation, &exit, &kernel, &user); err != nil {
		return 0, err
	}
	// Kernel and user FILETIMEs are durations in 100 ns ticks.
	ticks := func(t syscall.Filetime) uint64 {
		return uint64(t.HighDateTime)<<32 | uint64(t.LowDateTime)
	}
	return float64(ticks(kernel)+ticks(user)) / 1e7, nil
}
