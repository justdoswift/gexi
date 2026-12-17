package sweet

import (
	"embed"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// HarnessVersion is the version of sweet's embedded Pi harness.
const HarnessVersion = "0.0.1"

// harnessFiles is the harness source, compiled into sweet so the extensions
// travel with the binary. They are written out only to a folder Pi can load
// them from; Pi itself stays untouched and keeps updating on its own.
//
//go:embed harness/extensions/*.ts
var harnessFiles embed.FS

// InstallHarness writes the embedded harness extensions to a folder Pi can
// load with -e and returns their paths in a stable order. Unchanged files
// are left alone so Pi's watcher does not see a reload. SWEET_HARNESS_DIR
// overrides the folder, which tests use to stay out of the real one.
func InstallHarness() ([]string, error) {
	dir := os.Getenv("SWEET_HARNESS_DIR")
	if dir == "" {
		base, err := os.UserConfigDir()
		if err != nil {
			return nil, err
		}
		dir = filepath.Join(base, "sweet", "harness")
	}
	dir = filepath.Join(dir, "extensions")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	entries, err := harnessFiles.ReadDir("harness/extensions")
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".ts") {
			continue
		}
		data, err := harnessFiles.ReadFile("harness/extensions/" + e.Name())
		if err != nil {
			return nil, err
		}
		path := filepath.Join(dir, e.Name())
		if old, err := os.ReadFile(path); err != nil || string(old) != string(data) {
			if err := os.WriteFile(path, data, 0o644); err != nil {
				return nil, err
			}
		}
		paths = append(paths, path)
	}
	sort.Strings(paths)
	return paths, nil
}

// HarnessArgs is the Pi arguments that load every harness extension. A
// failure to install the harness leaves Pi running without it rather than
// failing the session.
func HarnessArgs() []string {
	paths, err := InstallHarness()
	if err != nil {
		return nil
	}
	args := make([]string, 0, len(paths)*2)
	for _, path := range paths {
		args = append(args, "-e", path)
	}
	return args
}
