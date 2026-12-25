package main

import (
	"testing"
	"time"
)

func TestResourceKernelOf(t *testing.T) {
	cases := []struct {
		cmdline string
		want    string
	}{
		{"/Users/me/.local/share/sweet/versions/0.0.60/bin/pi --mode rpc -e /x/harness/extensions/ego-browser.ts", "pi"},
		{"/tmp/pig-eval/bin/pig -e /x/harness/sweet-harness --mode rpc", "pig"},
		{"/usr/bin/node /x/node_modules/@earendil-works/pi-coding-agent/dist/bundle/cli.js --mode rpc", "pi"},
		{"/opt/piglet-essentials --mode rpc", "pig"},
		{"/bin/zsh -l", ""},
		{"/Applications/Gexi.app/Contents/MacOS/gexi", ""},
		{"/usr/bin/node /tmp/server.js", ""},
		{"", ""},
	}
	for _, c := range cases {
		if got := resourceKernelOf(c.cmdline); got != c.want {
			t.Errorf("resourceKernelOf(%q) = %q, want %q", c.cmdline, got, c.want)
		}
	}
}

func TestParseResourceProcsKeepsArgs(t *testing.T) {
	out := "  100     1   100  40000   1.2   4:03.67 /bin/zsh -l\n" +
		"  101   100   101  12000   0.0   0:00.10 /Users/me/sweet/bin/pi --mode rpc -e /x/a.ts\n"
	procs, err := parseResourceProcs(out)
	if err != nil || len(procs) != 2 {
		t.Fatalf("parseResourceProcs = %+v, %v", procs, err)
	}
	if procs[0].cmdline != "/bin/zsh -l" || procs[1].cmdline != "/Users/me/sweet/bin/pi --mode rpc -e /x/a.ts" {
		t.Errorf("cmdlines = %q, %q", procs[0].cmdline, procs[1].cmdline)
	}
	if got := resourceKernelOf(procs[1].cmdline); got != "pi" {
		t.Errorf("parsed pi kernel = %q", got)
	}
}

func TestResourceAgentDisplay(t *testing.T) {
	cases := []struct {
		agent, kernel, want string
	}{
		{"Sweet", "pi", "sweet"},
		{"Sweet", "pig", "sweet-pig"},
		{"Sweet", "", "sweet"},
		{"sweet-pig", "pig", "sweet-pig"},
		{"sweet-go", "", "sweet-go"},
		{"Claude Code", "pi", "Claude Code"},
		{"", "", ""},
	}
	for _, c := range cases {
		if got := resourceAgentDisplay(c.agent, c.kernel); got != c.want {
			t.Errorf("resourceAgentDisplay(%q, %q) = %q, want %q", c.agent, c.kernel, got, c.want)
		}
	}
}

func TestResourceMeterKernelColumn(t *testing.T) {
	procs := []resourceProc{
		{pid: 10, ppid: 1, memoryBytes: 1 << 20, cmdline: "/Applications/Gexi.app/Contents/MacOS/gexi"},
		{pid: 20, ppid: 10, memoryBytes: 1 << 20, cmdline: "/bin/zsh -l"},
		{pid: 21, ppid: 20, memoryBytes: 10 << 20, cmdline: "/Users/me/sweet/bin/pi --mode rpc"},
		{pid: 30, ppid: 10, memoryBytes: 1 << 20, cmdline: "/bin/zsh -l"},
		{pid: 31, ppid: 30, memoryBytes: 8 << 20, cmdline: "/tmp/pig-eval/bin/pig --mode rpc"},
		{pid: 32, ppid: 31, memoryBytes: 2 << 20, cmdline: "/tmp/helper --serve"},
		{pid: 40, ppid: 10, memoryBytes: 1 << 20, cmdline: "/bin/zsh -l"},
		{pid: 50, ppid: 10, memoryBytes: 4 << 20, cmdline: "/Applications/Gexi.app/Contents/MacOS/gexi"},
		{pid: 60, ppid: 10, memoryBytes: 6 << 20, cmdline: "/tmp/pig-eval/bin/pig --mode rpc"},
	}
	roots := []resourceRoot{
		{id: "t1", title: "pi session", pid: 20, agent: "Sweet"},
		{id: "t2", title: "pig session", pid: 30, agent: "Claude Code"},
		{id: "t3", title: "shell", pid: 40},
		{id: "s1", title: "sweet app pig", pid: 60, agent: "Sweet", sweet: true},
	}
	m := buildResourceMeter(procs, nil, time.Second, 10, roots)
	if len(m.panes) != 3 {
		t.Fatalf("panes = %+v", m.panes)
	}
	if m.panes[0].kernel != "pi" || m.panes[1].kernel != "pig" || m.panes[2].kernel != "" {
		t.Errorf("terminal kernels = %q, %q, %q; want pi, pig, empty", m.panes[0].kernel, m.panes[1].kernel, m.panes[2].kernel)
	}
	if m.panes[0].agent != "Sweet" || m.panes[1].agent != "Claude Code" || m.panes[2].agent != "" {
		t.Errorf("terminal agents = %q, %q, %q; want Sweet, Claude Code, empty", m.panes[0].agent, m.panes[1].agent, m.panes[2].agent)
	}
	if len(m.sweetPanes) != 1 || m.sweetPanes[0].kernel != "pig" || m.sweetPanes[0].agent != "Sweet" {
		t.Errorf("sweet pane = %+v, want pig / Sweet", m.sweetPanes)
	}
	if m.gexi.kernel != "" {
		t.Errorf("GEXI row kernel = %q, want empty", m.gexi.kernel)
	}
}
