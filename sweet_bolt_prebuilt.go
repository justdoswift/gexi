package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// sweetBoltBase is the canonical Sweet-Bolt root shared by TUI and Sweet App.
func sweetBoltBase() string {
	if v := strings.TrimSpace(os.Getenv("SWEET_BOLT_HOME")); v != "" {
		return v
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".local", "share", "sweet-bolt")
}

// sweetBoltHarnessDir is the single harness directory used by TUI and Sweet App.
func sweetBoltHarnessDir() string {
	base := sweetBoltBase()
	if base == "" {
		return ""
	}
	return filepath.Join(base, "harness")
}

// sweetBoltOriginalPiPath is the unconverted Pi-Bolt executable.
func sweetBoltOriginalPiPath() string {
	if p := strings.TrimSpace(os.Getenv("SWEET_BOLT_PI")); p != "" {
		return p
	}
	base := sweetBoltBase()
	if base == "" {
		return "pi-bolt"
	}
	return filepath.Join(base, "pi-bolt", "pi")
}

type sweetBoltPrebuiltManifest struct {
	Version     string   `json:"version"`
	HarnessHash string   `json:"harness_hash"`
	BaseSize    int64    `json:"base_size"`
	BaseMtimeNs int64    `json:"base_mtime_ns"`
	Extensions  []string `json:"extensions,omitempty"`
	BuiltAt     string   `json:"built_at,omitempty"`
}

func sweetBoltHarnessHash(harnessRoot string) (string, error) {
	extDir := filepath.Join(harnessRoot, "extensions")
	entries, err := os.ReadDir(extDir)
	if err != nil {
		return "", err
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".ts") {
			continue
		}
		names = append(names, e.Name())
	}
	if len(names) == 0 {
		return "", os.ErrNotExist
	}
	sort.Strings(names)
	h := sha256.New()
	for _, name := range names {
		data, err := os.ReadFile(filepath.Join(extDir, name))
		if err != nil {
			return "", err
		}
		h.Write([]byte(name))
		h.Write([]byte{0})
		h.Write(data)
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func sweetBoltVersion(originalPi string) string {
	data, err := os.ReadFile(filepath.Join(filepath.Dir(originalPi), "pi-bolt.txt"))
	if err != nil {
		return ""
	}
	fields := strings.Fields(string(data))
	if len(fields) >= 2 && fields[0] == "Pi-Bolt" {
		return fields[1]
	}
	return ""
}

func sweetBoltPrebuiltKey(version, hash string) string {
	short := hash
	if len(short) > 16 {
		short = short[:16]
	}
	return version + "-" + short
}

func sweetBoltPrebuiltPath(base, originalPi string) string {
	info, err := os.Stat(originalPi)
	if err != nil || info.IsDir() || info.Mode()&0o111 == 0 {
		return ""
	}
	version := sweetBoltVersion(originalPi)
	if version == "" {
		return ""
	}
	hash, err := sweetBoltHarnessHash(filepath.Join(base, "harness"))
	if err != nil {
		return ""
	}
	dir := filepath.Join(base, "prebuilt", sweetBoltPrebuiltKey(version, hash))
	raw, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		return ""
	}
	var m sweetBoltPrebuiltManifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return ""
	}
	if m.Version != version || m.HarnessHash != hash || m.BaseSize != info.Size() || m.BaseMtimeNs != info.ModTime().UnixNano() {
		return ""
	}
	bin := filepath.Join(dir, "pi")
	binInfo, err := os.Stat(bin)
	if err != nil || binInfo.IsDir() || binInfo.Mode()&0o111 == 0 {
		return ""
	}
	return bin
}

func envWithValue(env []string, key, value string) []string {
	prefix := key + "="
	out := make([]string, 0, len(env)+1)
	for _, kv := range env {
		if !strings.HasPrefix(kv, prefix) {
			out = append(out, kv)
		}
	}
	return append(out, prefix+value)
}

// sweetBoltMaybeStartPrebuild asks the installed Sweet CLI to refresh the
// precompiled cache when it is missing or stale. Old Sweet versions reject
// the hidden flag and exit harmlessly; the current session keeps the original
// Pi-Bolt meanwhile.
func sweetBoltMaybeStartPrebuild() {
	if os.Getenv("SWEET_BOLT_NO_PRECOMPILE") == "1" {
		return
	}
	if strings.TrimSpace(os.Getenv("SWEET_BOLT_PI")) != "" {
		return
	}
	base := sweetBoltBase()
	if base == "" {
		return
	}
	orig := sweetBoltOriginalPiPath()
	info, err := os.Stat(orig)
	if err != nil || info.IsDir() || info.Mode()&0o111 == 0 {
		return
	}
	if sweetBoltPrebuiltPath(base, orig) != "" {
		return
	}
	version := sweetBoltVersion(orig)
	hash, err := sweetBoltHarnessHash(filepath.Join(base, "harness"))
	if err != nil || version == "" {
		return
	}
	marker := filepath.Join(base, "prebuilt", ".failed-"+sweetBoltPrebuiltKey(version, hash))
	if mi, err := os.Stat(marker); err == nil && time.Since(mi.ModTime()) < time.Hour {
		return
	}
	bin := sweetExecutable()
	if bin == "" {
		return
	}
	cmd := exec.Command(bin, "--prebuild-bolt")
	cmd.Env = envWithValue(cleanEnvironment(os.Environ()), "SWEET_BOLT_HOME", base)
	cmd.Stdin = nil
	cmd.Stdout = nil
	cmd.Stderr = nil
	if err := cmd.Start(); err != nil {
		return
	}
	_ = cmd.Process.Release()
}
