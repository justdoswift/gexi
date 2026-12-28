package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"

	"github.com/justdoswift/gexi/locales"
)

// resourceProc is one process of the table the resource popover reads.
// memoryBytes is physical footprint on macOS (RSS only as a fallback when
// the platform query fails); cpuSec is the process's cumulative user+system
// CPU time, as ps reports it; psCPU is ps's recent CPU percentage, used
// until a second sample can give a delta.
type resourceProc struct {
	pid         int
	ppid        int
	pgid        int
	memoryBytes int64
	cpuSec      float64
	psCPU       float64
	// cmdline is ps's args column: the process command with its arguments,
	// used to tell the pi and pig agent kernels apart per session row.
	cmdline string
}

// resourceRoot names one terminal's process tree: the pane's shell pid is
// the root, and every descendant of it belongs to that terminal.
type resourceRoot struct {
	id    string
	title string
	pid   int
	// agent is the pane's agent product name (Sweet, Claude Code, ...), or
	// empty when the pane has not been recognized as an agent yet.
	agent string
	// sweet marks a Sweet App pane's Pi child rather than a terminal shell.
	sweet bool
}

// resourceRow is what one row of the popover shows: a title, memory in
// bytes, CPU percent, and how many processes were summed into it.
type resourceRow struct {
	title       string
	memoryBytes int64
	cpu         float64
	procs       int
	// kernel is the agent kernel found in the row's process tree: "pi",
	// "pig", or "" when the row runs neither.
	kernel string
	// agent is the pane's agent product name (Sweet, Claude Code, ...).
	agent string
}

// resourceMeter is one reading of the popover: the app itself, every live
// terminal, the terminals' subtotal and the grand total. loading and err are
// what the panel shows before the first reading or when ps fails.
type resourceMeter struct {
	loading    bool
	err        string
	gexi       resourceRow
	panes      []resourceRow
	sweetPanes []resourceRow

	termMemory  int64
	termCPU     float64
	sweetMemory int64
	sweetCPU    float64
	totalMemory int64
	totalCPU    float64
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
	collect := func(root int, skip map[int]bool) (memory int64, cpu float64, n int, kernel string) {
		if _, ok := byPID[root]; !ok {
			return 0, 0, 0, ""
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
			memory += p.memoryBytes
			cpu += cpuOf(p)
			n++
			if k := resourceKernelOf(p.cmdline); k == "pig" {
				kernel = "pig"
			} else if k == "pi" && kernel == "" {
				kernel = "pi"
			}
			for _, child := range children[pid] {
				if !seen[child] && !skip[child] {
					seen[child] = true
					queue = append(queue, child)
				}
			}
		}
		return memory, cpu, n, kernel
	}

	for _, root := range roots {
		if root.pid <= 0 || claimed[root.pid] {
			continue
		}
		if _, alive := byPID[root.pid]; !alive {
			continue
		}
		memory, cpu, n, kernel := collect(root.pid, claimed)
		if n == 0 {
			continue
		}
		title := strings.TrimSpace(root.title)
		if root.sweet {
			if title == "" {
				title = locales.NewSweetApp()
			}
			m.sweetPanes = append(m.sweetPanes, resourceRow{title: title, memoryBytes: memory, cpu: cpu, procs: n, kernel: kernel, agent: root.agent})
			m.sweetMemory += memory
			m.sweetCPU += cpu
			continue
		}
		if title == "" {
			title = "Terminal"
		}
		m.panes = append(m.panes, resourceRow{title: title, memoryBytes: memory, cpu: cpu, procs: n, kernel: kernel, agent: root.agent})
		m.termMemory += memory
		m.termCPU += cpu
	}

	if selfPID > 0 && byPID[selfPID].pid == selfPID {
		memory, cpu, n, _ := collect(selfPID, claimed)
		m.gexi = resourceRow{title: "GEXI", memoryBytes: memory, cpu: cpu, procs: n}
	}
	m.totalMemory = m.gexi.memoryBytes + m.termMemory + m.sweetMemory
	m.totalCPU = m.gexi.cpu + m.termCPU + m.sweetCPU
	return m
}

// readResourceProcs asks ps for every process's tree links, recent CPU and
// cumulative CPU time, then measures physical footprint for Gexi, the live
// terminals and their descendants. It runs off the UI thread; the ps process
// itself is dropped so it never shows up as a child of Gexi.
func readResourceProcs(roots []resourceRoot, selfPID int) ([]resourceProc, error) {
	cmd := exec.Command("/bin/ps", "-axo", "pid=,ppid=,pgid=,rss=,%cpu=,cputime=,args=")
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
	needed := resourceTreePIDs(procs, roots, selfPID)
	for i := range procs {
		if needed[procs[i].pid] {
			if bytes, err := physicalFootprintBytes(procs[i].pid); err == nil && bytes > 0 {
				procs[i].memoryBytes = bytes
			}
		}
	}
	return procs, nil
}

// resourceTreePIDs marks Gexi, the live terminal roots and all descendants
// so physical footprint lookups do not walk unrelated applications.
func resourceTreePIDs(procs []resourceProc, roots []resourceRoot, selfPID int) map[int]bool {
	children := make(map[int][]int, len(procs))
	byPID := make(map[int]bool, len(procs))
	for _, p := range procs {
		if p.pid <= 0 {
			continue
		}
		byPID[p.pid] = true
		children[p.ppid] = append(children[p.ppid], p.pid)
	}
	queue := make([]int, 0, len(roots)+1)
	if selfPID > 0 && byPID[selfPID] {
		queue = append(queue, selfPID)
	}
	for _, root := range roots {
		if root.pid > 0 && byPID[root.pid] {
			queue = append(queue, root.pid)
		}
	}
	needed := make(map[int]bool, len(queue))
	for len(queue) > 0 {
		pid := queue[0]
		queue = queue[1:]
		if needed[pid] {
			continue
		}
		needed[pid] = true
		queue = append(queue, children[pid]...)
	}
	return needed
}

// parseResourceProcs reads the fixed six-column ps output plus the trailing
// args column (the command with its arguments). A line that does not parse is
// skipped: ps can list a process that exits mid-walk.
func parseResourceProcs(out string) ([]resourceProc, error) {
	var procs []resourceProc
	for _, line := range strings.Split(out, "\n") {
		rest := strings.TrimLeft(line, " \t")
		if rest == "" {
			continue
		}
		var f [6]string
		ok := true
		start := 0
		for i := 0; i < 6; i++ {
			for start < len(rest) && (rest[start] == ' ' || rest[start] == '\t') {
				start++
			}
			if start >= len(rest) {
				ok = false
				break
			}
			end := start
			for end < len(rest) && rest[end] != ' ' && rest[end] != '\t' {
				end++
			}
			f[i] = rest[start:end]
			start = end
		}
		if !ok {
			continue
		}
		cmdline := strings.TrimSpace(rest[start:])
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
			pid: pid, ppid: ppid, pgid: pgid, memoryBytes: rss * 1024, cpuSec: cpu, psCPU: pct, cmdline: cmdline,
		})
	}
	return procs, nil
}

// resourceAgentDisplay folds the Sweet runtime into the agent label shown in
// the resource panel: pi Sweet is sweet, pig Sweet is sweet-pig, and sweet-go
// / sweet-bolt stay as they are. Other agent names are left as they are.
func resourceAgentDisplay(agent, kernel string) string {
	switch agent {
	case agentSweet.name():
		if kernel == "pig" {
			return agentSweetPig.name()
		}
		return "sweet"
	case agentSweetPig.name():
		return agentSweetPig.name()
	case agentSweetGo.name():
		return agentSweetGo.name()
	case agentSweetBolt.name():
		return agentSweetBolt.name()
	case agentSweetBlood.name():
		return agentSweetBlood.name()
	}
	return agent
}

// resourceKernelOf names the agent kernel a process command line runs: "pig"
// for a PiG executable (or a Piglet binary), "pi" for Pi, "" otherwise. A
// process tree containing both prefers pig, the outer agent kernel: a pi
// child of a subagent or helper does not relabel a pig session.
func resourceKernelOf(cmdline string) string {
	found := ""
	for _, raw := range strings.Fields(cmdline) {
		tok := strings.Trim(raw, "\"'")
		if tok == "" {
			continue
		}
		base := filepath.Base(tok)
		switch {
		case base == "pig" || base == "piglet" || strings.HasPrefix(base, "piglet-") ||
			strings.Contains(tok, "/PiG/cmd/pig") || strings.Contains(tok, "Pi-in-Go/PiG"):
			return "pig"
		case base == "pi" || base == "pi.mjs" || base == "pi.js" ||
			strings.Contains(tok, "pi-coding-agent"):
			if found == "" {
				found = "pi"
			}
		}
	}
	return found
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
		if p == nil {
			continue
		}
		if p.sweet != nil {
			if p.sweet.rpc == nil {
				continue
			}
			pid := p.sweet.rpc.pid()
			if pid <= 0 {
				continue
			}
			title := strings.TrimSpace(p.Label)
			if title == "" {
				for _, m := range p.sweet.msgs {
					if m.FromUser && strings.TrimSpace(m.Text) != "" {
						title = strings.Join(strings.Fields(m.Text), " ")
						break
					}
				}
			}
			if title == "" {
				title = locales.NewSweetApp()
			}
			if r := []rune(title); len(r) > 28 {
				title = string(r[:28]) + "…"
			}
			roots = append(roots, resourceRoot{id: p.ID, title: title, pid: pid, agent: agentSweet.name(), sweet: true})
			continue
		}
		if p.cmd == nil || p.cmd.Process == nil {
			continue
		}
		pid := p.cmd.Process.Pid
		if pid <= 0 {
			continue
		}
		agent := ""
		if p.agent != nil && p.agent.Kind != "" {
			agent = p.agent.Kind.name()
		} else if p.nameKind != "" {
			agent = p.nameKind.name()
		}
		roots = append(roots, resourceRoot{id: p.ID, title: p.title(), pid: pid, agent: agent})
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

		procs, err := readResourceProcs(roots, os.Getpid())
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
