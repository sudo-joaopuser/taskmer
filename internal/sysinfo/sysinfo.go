// Package sysinfo reads processor, memory and disk usage from Linux.
package sysinfo

import (
	"errors"
	"os"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

// CPU measures how busy each core is between two samples.
type CPU struct{ busy, total []uint64 }

// Sample returns the usage of each core, in percent, since the last sample.
func (c *CPU) Sample() []int {
	b, err := os.ReadFile("/proc/stat")
	if err != nil {
		return nil
	}
	busy, total := parseStat(string(b))
	out := make([]int, len(busy))
	if len(c.total) == len(total) {
		for i := range out {
			if t := total[i] - c.total[i]; total[i] > c.total[i] && busy[i] >= c.busy[i] {
				out[i] = int(min((busy[i]-c.busy[i])*100/t, 100))
			}
		}
	}
	c.busy, c.total = busy, total
	return out
}

func parseStat(s string) (busy, total []uint64) {
	for line := range strings.Lines(s) {
		f := strings.Fields(line)
		if len(f) < 5 || !strings.HasPrefix(f[0], "cpu") || f[0] == "cpu" {
			continue
		}
		var sum, idle uint64
		for i, v := range f[1:min(len(f), 9)] { // guest time is already in user time
			n, _ := strconv.ParseUint(v, 10, 64)
			sum += n
			if i == 3 || i == 4 { // idle and iowait
				idle += n
			}
		}
		busy, total = append(busy, sum-idle), append(total, sum)
	}
	return busy, total
}

// Usage is an amount in bytes.
type Usage struct{ Used, Total uint64 }

// Percent is how full it is.
func (u Usage) Percent() int {
	if u.Total == 0 {
		return 0
	}
	return int(u.Used * 100 / u.Total)
}

// Memory returns the memory in use, not counting caches.
func Memory() (Usage, error) {
	b, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return Usage{}, err
	}
	return parseMeminfo(string(b))
}

func parseMeminfo(s string) (Usage, error) {
	kb := map[string]uint64{}
	for line := range strings.Lines(s) {
		if f := strings.Fields(line); len(f) >= 2 {
			kb[f[0]], _ = strconv.ParseUint(f[1], 10, 64)
		}
	}
	total, free := kb["MemTotal:"], kb["MemAvailable:"]
	if total == 0 || free > total {
		return Usage{}, errors.New("memory usage is not available")
	}
	return Usage{(total - free) * 1024, total * 1024}, nil
}

// Disk returns the space used in the file system that holds path.
func Disk(path string) (Usage, error) {
	var st unix.Statfs_t
	if err := unix.Statfs(path, &st); err != nil {
		return Usage{}, err
	}
	size := uint64(st.Bsize)
	used := (st.Blocks - st.Bfree) * size
	return Usage{used, used + st.Bavail*size}, nil // like df
}
