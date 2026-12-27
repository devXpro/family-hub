package runtime

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// The machine's memory and CPU from /proc (the deployer's container sees the host's /proc/meminfo and /proc/stat).

// memInfo is what /proc/meminfo says, in bytes.
type memInfo struct {
	Total     uint64
	Available uint64
}

// parseMemInfo reads MemTotal and MemAvailable (kB) of /proc/meminfo.
func parseMemInfo(data []byte) (memInfo, error) {
	var m memInfo
	var haveTotal, haveAvail bool
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 2 {
			continue
		}
		v, err := strconv.ParseUint(f[1], 10, 64)
		if err != nil {
			continue
		}
		if len(f) >= 3 && f[2] == "kB" {
			v *= 1024
		}
		switch f[0] {
		case "MemTotal:":
			m.Total, haveTotal = v, true
		case "MemAvailable:":
			m.Available, haveAvail = v, true
		}
	}
	if !haveTotal || !haveAvail {
		return memInfo{}, errors.New("/proc/meminfo has no MemTotal or MemAvailable")
	}
	if m.Available > m.Total {
		m.Available = m.Total
	}
	return m, nil
}

// cpuTimes is the first line of /proc/stat: the jiffies of all cores together, busy and in all.
type cpuTimes struct {
	Busy  uint64
	Total uint64
}

// parseProcStat reads the "cpu" line of /proc/stat: user nice system idle iowait irq softirq steal (guest and
// guest_nice are already inside user and nice). Busy is everything but idle and iowait.
func parseProcStat(data []byte) (cpuTimes, error) {
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 5 || f[0] != "cpu" {
			continue
		}
		var t cpuTimes
		for i, s := range f[1:] {
			if i >= 8 {
				break // guest and guest_nice are counted in user and nice already
			}
			v, err := strconv.ParseUint(s, 10, 64)
			if err != nil {
				return cpuTimes{}, fmt.Errorf("/proc/stat: %q is no number", s)
			}
			t.Total += v
			if i != 3 && i != 4 { // idle, iowait
				t.Busy += v
			}
		}
		return t, nil
	}
	return cpuTimes{}, errors.New("/proc/stat has no cpu line")
}

// cpuPercent is the busy share between two readings, 0 to 100; 0 when they do not move forward.
func cpuPercent(prev, cur cpuTimes) float64 {
	if cur.Total <= prev.Total || cur.Busy < prev.Busy {
		return 0
	}
	return clampPercent(float64(cur.Busy-prev.Busy) / float64(cur.Total-prev.Total) * 100)
}

func clampPercent(p float64) float64 {
	switch {
	case p < 0:
		return 0
	case p > 100:
		return 100
	}
	return p
}
