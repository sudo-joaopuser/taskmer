package runner

import (
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// killAfter is how long a canceled step has to finish by itself.
const killAfter = 10 * time.Second

// endSession stops every process of a session, first politely. A session is
// used rather than a process group because build tools such as ninja put each
// child in a group of its own.
func endSession(sid int, polite syscall.Signal, patience time.Duration) {
	deadline := time.Now().Add(patience)
	asked := map[int]bool{}
	for {
		pids := sessionPIDs(sid)
		if len(pids) == 0 {
			return
		}
		late := time.Now().After(deadline)
		for _, pid := range pids {
			if late {
				_ = syscall.Kill(pid, syscall.SIGKILL)
			} else if !asked[pid] {
				asked[pid] = true
				_ = syscall.Kill(pid, polite)
			}
		}
		if time.Now().After(deadline.Add(2 * time.Second)) {
			return // owned by another user, or stuck in the kernel
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// sessionPIDs lists the live processes of a session.
func sessionPIDs(sid int) []int {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	var out []int
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		b, err := os.ReadFile("/proc/" + e.Name() + "/stat")
		if err != nil {
			continue
		}
		// The name is in parentheses and can contain anything. After it come
		// the state, the parent, the group and the session.
		s := string(b)
		f := strings.Fields(s[strings.LastIndexByte(s, ')')+1:])
		if len(f) > 3 && f[0] != "Z" && f[3] == strconv.Itoa(sid) {
			out = append(out, pid)
		}
	}
	return out
}
