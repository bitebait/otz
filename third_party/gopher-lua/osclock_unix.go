//go:build aix || darwin || dragonfly || freebsd || linux || netbsd || openbsd || solaris

package lua

import (
	"syscall"
	"time"
)

func processCPUSeconds() (float64, error) {
	var usage syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &usage); err != nil {
		return 0, err
	}
	// Lua 5.1's clock reports user and system CPU time in seconds.
	return float64(usage.Utime.Nano()+usage.Stime.Nano()) / float64(time.Second), nil
}
