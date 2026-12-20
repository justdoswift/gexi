package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
)

// resourceProc is one process of the table the resource popover reads. RSS
// is in KiB and cpuSec is the process's cumulative user+system CPU time, as
// ps reports them; psCPU is ps's own recent CPU utilization percentage, used
// until a second sample can give a delta.
type resourceProc struct {
	pid    int
	ppid   int
	pgid   int
	rssKB  int64
	cpuSec float64
	psCPU  float64
}

// resourceRoot names one terminal's process tree: the pane's shell pid is
// the root, and every descendant of it belongs to that terminal.
type resourceRoot struct {
	id    string
	title string
	pid   int
}

// resourceRow is what one row of the popover shows: a title, resident memory
// in bytes, CPU percent, and how many processes were summed into it.
type resourceRow struct {
	title string
	rss   int64
	cpu   float64
	procs int
}

// resourceMeter is one reading of the popover: the app itself, every live
// terminal, the terminals' subtotal and the grand total. loading and err are
// what the panel shows before the first reading or when ps fails.
type resourceMeter struct {
	loading bool
	err     string
	gexi    resourceRow
	panes   []resourceRow

	termRSS  int64
	termCPU  float64
	totalRSS int64
	totalCPU float64
}

// resourceCPUTotals indexes cumulative CPU seconds by pid for the next
// sample's delta.
func resourceCPUTotals(procs []resourceProc) map[int]float64 {
	out := make(map[int]float64, len(procs))
	for _, p := range procs {
		out[p.pid] = p.cpuSec
	}
	return out
}

// buildResourceMeter turns one process snapshot into the popover's rows. It
// is pure so its accounting is tested without reading the live process
// table. prevCPU is the previous snapshot's cumulative CPU seconds (nil on
// the first reading, where ps's own percentage stands in), elapsed is the
// wall time between the two snapshots, and roots are the live panes in the
// order the sidebar lists them.
func buildResourceMeter(procs []resourceProc, prevCPU map[int]float64, elapsed time.Duration, selfPID int, roots []resourceRoot) resourceMeter {
	byPID := make(map[int]resourceProc, len(procs))
	children := make(map[int][]int, len(procs))
	for _, p := range procs {
		if p.pid <= 0 {
			continue
		}
		byPID[p.pid] = p
		children[p.ppid] = append(children[p.ppid], p.pid)
	}

	var m resourceMeter
	claimed := make(map[int]bool, len(procs))

	cpuOf := func(p resourceProc) float64 {
		if prevCPU != nil && elapsed > 0 {
			if before, ok := prevCPU[p.pid]; ok {
				if d := p.cpuSec - before; d > 0 {
					return d / elapsed.Seconds() * 100
				}
				return 0
			}
		}
		if p.psCPU > 0 {
			return p.psCPU
		}
		return 0
	}

	// collect walks pid's process tree, skipping anything already claimed by
	// another row, and claims what it visits. Gexi's row is collected after
	// the terminal rows, so the terminal subshells under it are not counted
	// twice: the app row is the app and its non-terminal helpers.
	collect := func(root int, skip map[int]bool) (rss int64, cpu float64, n int) {
		if _, ok := byPID[root]; !ok {
			return 0, 0, 0
		}
		queue := []int{root}
		seen := map[int]bool{root: true}
		for len(queue) > 0 {
			pid := queue[0]
			queue = queue[1:]
			if skip[pid] {
				continue
			}
			skip[pid] = true
			p := byPID[pid]
			rss += p.rssKB * 1024
			cpu += cpuOf(p)
			n++
			for _, child := range children[pid] {
				if !seen[child] && !skip[child] {
					seen[child] = true
					queue = append(queue, child)
				}
			}
		}
		return rss, cpu, n
	}

	for _, root := range roots {
		if root.pid <= 0 || claimed[root.pid] {
			continue
		}
		if _, alive := byPID[root.pid]; !alive {
			continue
		}
		rss, cpu, n := collect(root.pid, claimed)
		if n == 0 {
			continue
		}
		title := strings.TrimSpace(root.title)
		if title == "" {
			title = "Terminal"
		}
		m.panes = append(m.panes, resourceRow{title: title, rss: rss, cpu: cpu, procs: n})
		m.termRSS += rss
		m.termCPU += cpu
	}

	if selfPID > 0 && byPID[selfPID].pid == selfPID {
		rss, cpu, n := collect(selfPID, claimed)
		m.gexi = resourceRow{title: "GEXI", rss: rss, cpu: cpu, procs: n}
	}
	m.totalRSS = m.gexi.rss + m.termRSS
	m.totalCPU = m.gexi.cpu + m.termCPU
	return m
}

// readResourceProcs asks ps for every process's tree links, resident memory,
// recent CPU and cumulative CPU time. It runs off the UI thread; the ps
// process itself is dropped so it never shows up as a child of Gexi.
func readResourceProcs() ([]resourceProc, error) {
	cmd := exec.Command("/bin/ps", "-axo", "pid=,ppid=,pgid=,rss=,%cpu=,cputime=")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return nil, fmt.Errorf("%s", msg)
		}
		return nil, err
	}
	procs, err := parseResourceProcs(string(out))
	if err != nil {
		return nil, err
	}
	if cmd.Process != nil {
		skip := cmd.Process.Pid
		kept := procs[:0]
		for _, p := range procs {
			if p.pid != skip {
				kept = append(kept, p)
			}
		}
		procs = kept
	}
	return procs, nil
}

// parseResourceProcs reads the fixed six-column ps output. A line that does
// not parse is skipped: ps can list a process that exits mid-walk.
func parseResourceProcs(out string) ([]resourceProc, error) {
	var procs []resourceProc
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) < 6 {
			continue
		}
		pid, err := strconv.Atoi(f[0])
		if err != nil {
			continue
		}
		ppid, err := strconv.Atoi(f[1])
		if err != nil {
			continue
		}
		pgid, _ := strconv.Atoi(f[2])
		rss, err := strconv.ParseInt(f[3], 10, 64)
		if err != nil {
			continue
		}
		pct, _ := strconv.ParseFloat(f[4], 64)
		cpu, ok := parseResourceCPUTime(f[5])
		if !ok {
			continue
		}
		procs = append(procs, resourceProc{
			pid: pid, ppid: ppid, pgid: pgid, rssKB: rss, cpuSec: cpu, psCPU: pct,
		})
	}
	return procs, nil
}

// parseResourceCPUTime reads ps's cumulative CPU time: seconds, MM:SS.cc,
// HH:MM:SS, optional DD- day prefix and fractional seconds.
func parseResourceCPUTime(s string) (float64, bool) {
	days := 0
	if i := strings.IndexByte(s, '-'); i >= 0 {
		d, err := strconv.Atoi(s[:i])
		if err != nil {
			return 0, false
		}
		days = d
		s = s[i+1:]
	}
	parts := strings.Split(s, ":")
	if len(parts) < 1 || len(parts) > 3 {
		return 0, false
	}
	mult := []float64{1, 60, 3600}
	var total float64
	for i := len(parts) - 1; i >= 0; i-- {
		v, err := strconv.ParseFloat(parts[i], 64)
		if err != nil {
			return 0, false
		}
		total += v * mult[len(parts)-1-i]
	}
	return float64(days)*86400 + total, true
}

// formatResourceBytes writes resident memory the way the panel's narrow
// column reads it: megabytes below a gigabyte, gigabytes above.
func formatResourceBytes(n int64) string {
	if n <= 0 {
		return "0 MB"
	}
	mb := float64(n) / (1 << 20)
	if mb >= 1024 {
		return fmt.Sprintf("%.1f GB", mb/1024)
	}
	if mb >= 100 {
		return fmt.Sprintf("%.0f MB", mb)
	}
	return fmt.Sprintf("%.1f MB", mb)
}

// formatResourceCPU writes a CPU percentage; 100% is one core, so a busy
// multi-threaded terminal can read above 100%.
func formatResourceCPU(p float64) string {
	if p <= 0 || p != p { // zero, or NaN from an idle process's missing sample
		return "0.0%"
	}
	if p >= 100 {
		return fmt.Sprintf("%.0f%%", p)
	}
	return fmt.Sprintf("%.1f%%", p)
}

// resourceRoots lists the live panes and their shell pids, in sidebar order.
// Main thread only.
func (w *workspace) resourceRoots() []resourceRoot {
	var roots []resourceRoot
	for _, p := range w.livePanes() {
		if p == nil || p.cmd == nil || p.cmd.Process == nil {
			continue
		}
		pid := p.cmd.Process.Pid
		if pid <= 0 {
			continue
		}
		roots = append(roots, resourceRoot{id: p.ID, title: p.title(), pid: pid})
	}
	return roots
}

// toggleResourceMeter opens or closes the resource popover and starts its
// sampler the first time it opens. Main thread only.
func (w *workspace) toggleResourceMeter() {
	if w.resOpen {
		w.resOpen = false
		return
	}
	w.resOpen = true
	w.resSample = resourceMeter{loading: true}
	if !w.resRunning {
		w.resRunning = true
		go w.sampleResources()
	}
	w.invalidate()
}

// sampleResources samples the process table once a second while the popover
// is open, then posts the reading to the UI thread. It stops on the first
// tick after the popover closes, including when the popover closed itself
// from a click outside or Escape.
func (w *workspace) sampleResources() {
	const every = time.Second
	var prev map[int]float64
	var prevAt time.Time

	for {
		var open bool
		var roots []resourceRoot
		mygo.RunOnMain(func() {
			open = w.resOpen
			if open {
				roots = w.resourceRoots()
			} else {
				w.resRunning = false
			}
		})
		if !open {
			return
		}

		procs, err := readResourceProcs()
		now := time.Now()
		var m resourceMeter
		if err != nil {
			m = resourceMeter{err: err.Error()}
			prev, prevAt = nil, time.Time{}
		} else {
			var elapsed time.Duration
			if prev != nil {
				elapsed = now.Sub(prevAt)
				if elapsed > 3*time.Second {
					prev = nil
				}
			}
			m = buildResourceMeter(procs, prev, elapsed, os.Getpid(), roots)
			prev = resourceCPUTotals(procs)
			prevAt = now
		}

		mygo.RunOnMain(func() {
			if w.resOpen {
				w.resSample = m
				w.invalidate()
			}
		})

		time.Sleep(every)
	}
}
