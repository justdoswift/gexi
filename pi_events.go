package main

import (
	"os"
	"path/filepath"
	"strings"
)

// piAgentDir follows Pi's own config location: $PI_CODING_AGENT_DIR, or
// ~/.pi/agent when it is unset.
func piAgentDir() string {
	if dir := os.Getenv("PI_CODING_AGENT_DIR"); dir != "" {
		return dir
	}
	return filepath.Join(homeDir(), ".pi", "agent")
}

// piSessionsDir is where Pi keeps one folder per working directory, named
// after the path with its separators turned into dashes.
func piSessionsDir(dir, agentDir string) string {
	dir = filepath.Clean(dirOrHome(dir))
	safe := "--" + strings.NewReplacer("/", "-", ":", "-").Replace(strings.TrimLeft(dir, "/")) + "--"
	return filepath.Join(agentDir, "sessions", safe)
}

func dirOrHome(dir string) string {
	if dir != "" {
		return dir
	}
	return homeDir()
}
