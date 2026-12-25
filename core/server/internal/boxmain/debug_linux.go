//go:build debug

package boxmain

import (
	"syscall"
)

func rusageMaxRSS() float64 {
	ru := syscall.Rusage{}
	err := syscall.Getrusage(syscall.RUSAGE_SELF, &ru)
	if err != nil {
		return 0
	}
	rss := float64(ru.Maxrss)
	rss /= 1 << 10
	return rss
}
