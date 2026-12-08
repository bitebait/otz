//go:build !(aix || darwin || dragonfly || freebsd || linux || netbsd || openbsd || solaris || windows)

package lua

import "errors"

func processCPUSeconds() (float64, error) {
	return 0, errors.New("process CPU time is unavailable on this platform")
}
