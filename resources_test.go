package main

import (
	"math"
	"os"
	"runtime"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/justdoswift/gexi/locales"
)

func TestParseResourceCPUTime(t *testing.T) {
	cases := []struct {
		in   string
		want float64
		ok   bool
	}{
		{"0:00.00", 0, true},
		{"4:03.67", 243.67, true},
		{"1:02:03.50", 3723.5, true},
		{"2-01:00:00", 176400, true},
		{"12.5", 12.5, true},
		{"bad", 0, false},
		{"", 0, false},
		{"1:2:3:4", 0, false},
	}
	for _, c := range cases {
		got, ok := parseResourceCPUTime(c.in)
		if ok != c.ok || (ok && math.Abs(got-c.want) > 1e-6) {
			t.Errorf("parseResourceCPUTime(%q) = %v, %v; want %v, %v", c.in, got, ok, c.want, c.ok)
		}
	}
}

func TestParseResourceProcs(t *testing.T) {
	out := "  100     1   100  40000   1.2   4:03.67 /bin/zsh\n" +
		"  101   100   101  12000   0.0   0:00.10 /Applications/Gexi.app/Contents/Resources/bin/sweet-go\n" +
		"  103   100   103   9000   0.0   0:00.20 /Users/me/Library/Application Support/sweet/bin/pi\n" +
		"broken line here\n" +
		"  102     1   102  nope   0.5   0:01.00 /bin/zsh\n"
	procs, err := parseResourceProcs(out)
	if err != nil {
		t.Fatal(err)
	}
	if len(procs) != 3 {
		t.Fatalf("procs = %d, want 3: %+v", len(procs), procs)
	}
	a, b := procs[0], procs[1]
	if a.pid != 100 || a.ppid != 1 || a.pgid != 100 || a.memoryBytes != 40000*1024 || a.psCPU != 1.2 || math.Abs(a.cpuSec-243.67) > 1e-6 {
		t.Errorf("first proc = %+v", a)
	}
	if b.pid != 101 || b.ppid != 100 || math.Abs(b.cpuSec-0.1) > 1e-6 {
		t.Errorf("second proc = %+v", b)
	}
	if a.comm != "/bin/zsh" || b.comm != "/Applications/Gexi.app/Contents/Resources/bin/sweet-go" {
		t.Errorf("comm = %q and %q", a.comm, b.comm)
	}
	// A path with spaces stays one column rather than losing its tail.
	if c := procs[2]; c.comm != "/Users/me/Library/Application Support/sweet/bin/pi" {
		t.Errorf("comm with spaces = %q", c.comm)
	}
}

func TestResourceEngineClassifiesRuntimes(t *testing.T) {
	cases := []struct{ comm, want string }{
		{"/Applications/Gexi.app/Contents/Resources/bin/sweet-go", "sweet-go"},
		{"/Users/gepeng/.local/share/sweet/versions/sweet-pi/bin/pi", "sweet-pi"},
		{"/Users/gepeng/.local/share/sweet/versions/0.0.61/bin/pi", "sweet-pi"},
		{"/Users/gepeng/.local/share/sweet/current/bin/pi-rust", "sweet-pi-rust"},
		{"/bin/zsh", ""},
		{"sweet", ""},
		{"", ""},
	}
	for _, c := range cases {
		if got := resourceEngine(c.comm); got != c.want {
			t.Errorf("resourceEngine(%q) = %q, want %q", c.comm, got, c.want)
		}
	}
	if resourceEngineRank("sweet-go") <= resourceEngineRank("sweet-pi") {
		t.Errorf("sweet-go must outrank sweet-pi so a nested pi does not relabel the row")
	}
}

func TestResourceMeterAttributesTreesAndDelta(t *testing.T) {
	procs := []resourceProc{
		{pid: 100, ppid: 1, memoryBytes: 40000 * 1024, cpuSec: 10, psCPU: 1},
		{pid: 101, ppid: 100, memoryBytes: 10000 * 1024, cpuSec: 2, psCPU: 4},
		{pid: 200, ppid: 100, memoryBytes: 8000 * 1024, cpuSec: 1, psCPU: 0.5},   // terminal 1 shell
		{pid: 201, ppid: 200, memoryBytes: 50000 * 1024, cpuSec: 5, psCPU: 30},   // its agent
		{pid: 202, ppid: 201, memoryBytes: 2000 * 1024, cpuSec: 0.2, psCPU: 0.3}, // agent helper
		{pid: 300, ppid: 100, memoryBytes: 4000 * 1024, cpuSec: 0.5, psCPU: 0},   // terminal 2 shell
		{pid: 204, ppid: 202, memoryBytes: 1000 * 1024, cpuSec: 0.1, psCPU: 0, comm: "/opt/sweet/bin/sweet-go"},
		{pid: 400, ppid: 1, memoryBytes: 99999 * 1024, cpuSec: 99, psCPU: 50}, // another app
	}
	prev := map[int]float64{100: 9, 101: 1.75, 200: 0.5, 201: 4, 202: 0.1, 300: 0.5}
	roots := []resourceRoot{
		{id: "p1", title: "claude", pid: 200},
		{id: "p2", title: "", pid: 300},
		{id: "p3", title: "gone", pid: 999},
	}
	m := buildResourceMeter(procs, prev, time.Second, 100, roots)

	if len(m.panes) != 2 {
		t.Fatalf("panes = %+v, want the two live terminals", m.panes)
	}
	if m.panes[0].title != "claude" || m.panes[0].memoryBytes != 61000*1024 || math.Abs(m.panes[0].cpu-160) > 1e-6 || m.panes[0].procs != 4 {
		t.Errorf("terminal 1 = %+v", m.panes[0])
	}
	if m.panes[0].engine != "sweet-go" {
		t.Errorf("terminal 1 engine = %q, want the runtime found in its tree", m.panes[0].engine)
	}
	if m.panes[1].engine != "" {
		t.Errorf("terminal 2 engine = %q, want no engine for a bare shell", m.panes[1].engine)
	}
	if m.panes[1].title != "Terminal" || m.panes[1].memoryBytes != 4000*1024 || m.panes[1].cpu != 0 || m.panes[1].procs != 1 {
		t.Errorf("terminal 2 = %+v (a blank title takes Terminal, an idle process adds no CPU)", m.panes[1])
	}
	// GEXI keeps itself and its helper, not the shells under it or another app.
	if m.gexi.memoryBytes != 50000*1024 || math.Abs(m.gexi.cpu-125) > 1e-6 || m.gexi.procs != 2 {
		t.Errorf("GEXI row = %+v, want 50 MB, 125%%, 2 procs", m.gexi)
	}
	if m.termMemory != 65000*1024 || math.Abs(m.termCPU-160) > 1e-6 {
		t.Errorf("terminals subtotal = %d, %v", m.termMemory, m.termCPU)
	}
	if m.totalMemory != 115000*1024 || math.Abs(m.totalCPU-285) > 1e-6 {
		t.Errorf("total = %d, %v; want 115000 KiB and 285%%", m.totalMemory, m.totalCPU)
	}

	// First reading: no previous CPU time, so ps's recent percentage stands in.
	first := buildResourceMeter(procs, nil, 0, 100, roots)
	if math.Abs(first.gexi.cpu-5) > 1e-6 || math.Abs(first.panes[0].cpu-30.8) > 1e-6 {
		t.Errorf("first reading CPU = GEXI %v, terminal %v; want ps percentages 5 and 30.8", first.gexi.cpu, first.panes[0].cpu)
	}

	// A process that appeared since the previous reading uses its ps value,
	// while existing processes still use the delta.
	withNew := append(append([]resourceProc(nil), procs...), resourceProc{pid: 203, ppid: 200, memoryBytes: 1024 * 1024, cpuSec: 0.05, psCPU: 7.5})
	fresh := buildResourceMeter(withNew, prev, time.Second, 100, roots)
	if math.Abs(fresh.panes[0].cpu-167.5) > 1e-6 {
		t.Errorf("new process CPU = %v, want 160 + 7.5", fresh.panes[0].cpu)
	}
	if fresh.gexi.cpu != m.gexi.cpu {
		t.Errorf("GEXI CPU changed with a terminal's new child: %v vs %v", fresh.gexi.cpu, m.gexi.cpu)
	}
}

func TestFormatResourceUsage(t *testing.T) {
	bytesCases := []struct {
		in   int64
		want string
	}{
		{0, "0 MB"},
		{512 * 1024, "0.5 MB"},
		{86 << 20, "86.0 MB"},
		{201 << 20, "201 MB"},
		{1536 << 20, "1.5 GB"},
	}
	for _, c := range bytesCases {
		if got := formatResourceBytes(c.in); got != c.want {
			t.Errorf("formatResourceBytes(%d) = %q, want %q", c.in, got, c.want)
		}
	}
	cpuCases := []struct {
		in   float64
		want string
	}{
		{0, "0.0%"},
		{-1, "0.0%"},
		{math.NaN(), "0.0%"},
		{0.04, "0.0%"},
		{12.34, "12.3%"},
		{100, "100%"},
		{150.4, "150%"},
	}
	for _, c := range cpuCases {
		if got := formatResourceCPU(c.in); got != c.want {
			t.Errorf("formatResourceCPU(%v) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestResourceButtonSitsLeftOfSearchAndShowsMeter(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	w := &workspace{
		settings:  defaultSettings(),
		collapsed: map[string]bool{},
		gitInfo:   map[string]gitSummary{},
		gitBusy:   map[string]bool{},
		gitGen:    map[string]int{},
	}
	tester := ui.NewTester(w.chromeView, 760, 500)
	tester.SetLocale("en")
	tester.Frame()

	usage, ok := tester.Find(locales.ResourceUsage())
	if !ok {
		t.Fatalf("the resource button is not drawn; texts = %q", tester.Texts())
	}
	search, ok := tester.Find(locales.SearchProjects())
	if !ok {
		t.Fatalf("the search button is not drawn; texts = %q", tester.Texts())
	}
	if usage.X+usage.W > search.X+0.5 {
		t.Fatalf("resource button x=%.1f..%.1f is not left of search x=%.1f..%.1f", usage.X, usage.X+usage.W, search.X, search.X+search.W)
	}

	// A reading as the sampler would post it: the open popover draws the app,
	// each terminal, the terminal subtotal and the total with their values.
	w.resOpen = true
	w.resRunning = true // the test renders a given reading; no sampler is started
	w.resSample = resourceMeter{
		gexi:        resourceRow{title: "GEXI", memoryBytes: 86 << 20, cpu: 1.2, procs: 1},
		panes:       []resourceRow{{title: "claude", memoryBytes: 201 << 20, cpu: 15, procs: 2, engine: "sweet-go"}},
		termMemory:  201 << 20,
		termCPU:     15,
		totalMemory: 287 << 20,
		totalCPU:    16.2,
	}
	tester.Frame()
	for _, want := range []string{
		locales.ResourceUsage(),
		locales.ResourceLive(),
		locales.ResourceTotal(), "287", "MB", "16.2%",
		locales.ResourceProcess(), locales.ResourceMemory(), locales.ResourceCPU(),
		"GEXI", "86.0 MB", "1.2%",
		locales.ResourceTerminals(), "1", "201 MB", "15.0%",
		"claude", "sweet-go",
		locales.ResourceNote(),
		locales.ResourceReclaim(),
	} {
		if !tester.HasText(want) {
			t.Errorf("popover does not show %q; texts = %q", want, tester.Texts())
		}
	}
}

func TestResourcePopoverEmptyAndFailedStates(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	w := &workspace{
		settings:  defaultSettings(),
		collapsed: map[string]bool{},
		gitInfo:   map[string]gitSummary{},
		gitBusy:   map[string]bool{},
		gitGen:    map[string]int{},
	}
	tester := ui.NewTester(w.chromeView, 760, 500)
	tester.SetLocale("en")
	w.resOpen = true
	w.resRunning = true
	w.resSample = resourceMeter{gexi: resourceRow{title: "GEXI", memoryBytes: 86 << 20}}
	tester.Frame()
	if !tester.HasText(locales.ResourceNoTerminals()) {
		t.Errorf("a meter with no terminals does not say %q; texts = %q", locales.ResourceNoTerminals(), tester.Texts())
	}
	w.resSample = resourceMeter{err: "ps: broken"}
	tester.Frame()
	if !tester.HasText(locales.ResourceFailed()) || !tester.HasText("ps: broken") {
		t.Errorf("a failed sample shows %q; texts = %q", tester.Texts(), tester.Texts())
	}
}

func TestPhysicalFootprintCurrentProcess(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("proc_pid_rusage is macOS only")
	}
	got, err := physicalFootprintBytes(os.Getpid())
	if err != nil || got <= 0 {
		t.Fatalf("physicalFootprintBytes(self) = %d, %v; want positive footprint", got, err)
	}
}

func TestResourceTreePIDsMarksSelfRootsAndDescendants(t *testing.T) {
	procs := []resourceProc{
		{pid: 10, ppid: 1},
		{pid: 20, ppid: 10},
		{pid: 30, ppid: 20},
		{pid: 40, ppid: 1},
		{pid: 50, ppid: 40},
	}
	got := resourceTreePIDs(procs, []resourceRoot{{pid: 40}}, 10)
	for _, pid := range []int{10, 20, 30, 40, 50} {
		if !got[pid] {
			t.Errorf("resourceTreePIDs missing pid %d: %v", pid, got)
		}
	}
	if got[1] {
		t.Errorf("resourceTreePIDs unexpectedly includes parent pid 1: %v", got)
	}
}
