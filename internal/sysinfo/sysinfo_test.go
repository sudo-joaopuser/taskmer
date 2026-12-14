package sysinfo

import "testing"

func TestParse(t *testing.T) {
	busy, total := parseStat("cpu  1 1 1 1 1 1 1 1 1 1\ncpu0 10 0 10 70 10 0 0 0 99 99\ncpu1 1 1 1 1 1 1 1 1\nintr 5\n")
	if len(busy) != 2 || busy[0] != 20 || total[0] != 100 || busy[1] != 6 {
		t.Errorf("%v %v", busy, total)
	}
	u, err := parseMeminfo("MemTotal: 1000 kB\nMemFree: 1 kB\nMemAvailable: 250 kB\n")
	if err != nil || u.Percent() != 75 {
		t.Errorf("%v %v", u, err)
	}
}

func TestThisMachine(t *testing.T) {
	c := &CPU{}
	if c.Sample(); len(c.Sample()) == 0 {
		t.Error("no cores")
	}
	if u, err := Memory(); err != nil || u.Used == 0 {
		t.Error(u, err)
	}
	if u, err := Disk("/"); err != nil || u.Total == 0 {
		t.Error(u, err)
	}
	if _, err := Disk("/does/not/exist"); err == nil {
		t.Error("missing path accepted")
	}
}
