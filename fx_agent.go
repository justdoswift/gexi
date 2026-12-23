package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/egoist/mygo"
)

// fxPlatformDir is the resources subdirectory holding the bundled fx binary.
func fxPlatformDir() string {
	switch runtime.GOOS + "/" + runtime.GOARCH {
	case "darwin/arm64":
		return "darwin-arm64"
	case "darwin/amd64":
		return "darwin-x64"
	case "linux/amd64":
		return "linux-amd64"
	case "linux/arm64":
		return "linux-arm64"
	}
	return runtime.GOOS + "-" + runtime.GOARCH
}

func fxIsExecutable(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir() && info.Mode()&0o111 != 0
}

// bundledFxPath is the fx binary shipped inside Gexi.app, so choosing fx in
// the new-session menu needs no separate install. GEXI_FX overrides it for
// development or a custom build.
func bundledFxPath() string {
	if p := strings.TrimSpace(os.Getenv("GEXI_FX")); p != "" && fxIsExecutable(p) {
		return p
	}
	appRel := filepath.Join("bin", "fx")
	devRel := filepath.Join("resources", fxPlatformDir(), "bin", "fx")
	var candidates []string
	if dir, err := mygo.App.Path(mygo.PathResources); err == nil && dir != "" {
		candidates = append(candidates, filepath.Join(dir, appRel))
	}
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		candidates = append(candidates,
			filepath.Join(dir, "..", "Resources", appRel),
			filepath.Join(dir, "resources", fxPlatformDir(), "bin", "fx"),
			filepath.Join(dir, fxPlatformDir(), "bin", "fx"),
		)
	}
	if wd, err := os.Getwd(); err == nil {
		candidates = append(candidates, filepath.Join(wd, devRel))
	}
	for _, c := range candidates {
		if fxIsExecutable(c) {
			return filepath.Clean(c)
		}
	}
	return ""
}

// fxExecutable finds the bundled fx first, then falls back to fx on PATH.
func fxExecutable() string {
	if p := bundledFxPath(); p != "" {
		return p
	}
	if p, err := exec.LookPath("fx"); err == nil {
		return p
	}
	return "fx"
}

// fxLaunchRaw is fx's shell command word: the bundled path quoted for the
// shell, or the bare name on PATH.
func fxLaunchRaw() string {
	if p := bundledFxPath(); p != "" {
		return shellQuote(p)
	}
	return "fx"
}

// fxResumeCommand continues the latest fx conversation in the workspace.
func fxResumeCommand() string {
	return fxLaunchRaw() + " -c"
}
