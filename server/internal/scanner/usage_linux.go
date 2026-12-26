package scanner

import (
	"bytes"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

const lookEvery = time.Second

// watch adds up the memory of the process and of everything under it, once a second. Processor time comes with the end of
// the process: Linux adds the time of its children to it.
func watch(pid int) func() Usage {
	quit, peak := make(chan struct{}), make(chan int64)
	go func() {
		t := time.NewTicker(lookEvery)
		defer t.Stop()
		var most int64
		for {
			select {
			case <-quit:
				peak <- most
				return
			case <-t.C:
				most = max(most, memoryUnder(pid))
			}
		}
	}()
	return func() Usage { close(quit); return Usage{Memory: <-peak} }
}

func memoryUnder(root int) (sum int64) {
	children := map[int][]int{}
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return 0
	}
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
		if err != nil {
			continue
		}
		// "12 (name (x)) S 3 …": the name may hold anything, the parent is the second field after it.
		f := strings.Fields(string(stat[bytes.LastIndexByte(stat, ')')+1:]))
		if len(f) < 2 {
			continue
		}
		if parent, err := strconv.Atoi(f[1]); err == nil {
			children[parent] = append(children[parent], pid)
		}
	}
	seen := map[int]bool{}
	for todo := []int{root}; len(todo) > 0; {
		pid := todo[0]
		todo = todo[1:]
		if seen[pid] {
			continue
		}
		seen[pid] = true
		sum += memoryOf(pid)
		todo = append(todo, children[pid]...)
	}
	return sum
}

// memoryOf is the share of a process: browsers share much, which must not count once for each of their processes. Some
// systems do not tell the share; then it is all the process holds.
func memoryOf(pid int) int64 {
	for _, x := range []struct{ file, key string }{{"smaps_rollup", "Pss:"}, {"status", "VmRSS:"}} {
		b, err := os.ReadFile(fmt.Sprintf("/proc/%d/%s", pid, x.file))
		if err != nil {
			continue
		}
		for line := range strings.Lines(string(b)) {
			if rest, ok := strings.CutPrefix(line, x.key); ok {
				if kb, err := strconv.ParseInt(strings.TrimSuffix(strings.TrimSpace(rest), " kB"), 10, 64); err == nil {
					return kb << 10
				}
			}
		}
	}
	return 0
}
