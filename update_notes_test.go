package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const cumulativeNotes = `### 0.0.108

- 闲置会话改为右键恢复。

### 0.0.107

- 项目流程改成锚点加卡片。

### 0.0.106

- 侧栏搜索移入工具栏。

### 0.0.105

- 窗格卡片只保留一层边框。
`

func TestNotesSince(t *testing.T) {
	tests := []struct {
		name    string
		current string
		want    []string
	}{
		{"all newer versions", "0.0.105", []string{"0.0.108", "0.0.107", "0.0.106"}},
		{"only the versions skipped", "0.0.106", []string{"0.0.108", "0.0.107"}},
		{"the newest alone", "0.0.107", []string{"0.0.108"}},
		{"nothing newer", "0.0.108", nil},
		{"numeric fields", "0.0.9", []string{"0.0.108", "0.0.107", "0.0.106", "0.0.105"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := notesSince(cumulativeNotes, tt.current)
			for _, v := range tt.want {
				if !strings.Contains(got, "### "+v) {
					t.Errorf("notes since %s lack %s:\n%s", tt.current, v, got)
				}
			}
			if want := len(tt.want); want == 0 && got != "" {
				t.Errorf("notes since %s are %q, want none", tt.current, got)
			}
			for _, v := range []string{"0.0.108", "0.0.107", "0.0.106", "0.0.105"} {
				if containsVersion(tt.want, v) {
					continue
				}
				if strings.Contains(got, "### "+v) {
					t.Errorf("notes since %s still have %s:\n%s", tt.current, v, got)
				}
			}
		})
	}
}

func containsVersion(list []string, v string) bool {
	for _, have := range list {
		if have == v {
			return true
		}
	}
	return false
}

// TestNotesSinceWithoutVersions keeps the notes of releases published before
// the cumulative file: they have no section headings, and are shown whole.
func TestNotesSinceWithoutVersions(t *testing.T) {
	notes := "侧栏底部「闲置」里的会话，左键点一下不再直接恢复。"
	if got := notesSince(notes, "0.0.100"); got != notes {
		t.Fatalf("notes are %q, want them unchanged", got)
	}
}

func TestNotesSinceKeepAChangelog(t *testing.T) {
	notes := "### [0.0.108] - 2026-11-16\n\n- 新东西\n\n### [0.0.107] - 2026-11-15\n\n- 旧东西\n"
	got := notesSince(notes, "0.0.107")
	if !strings.Contains(got, "0.0.108") || strings.Contains(got, "0.0.107") {
		t.Fatalf("notes since 0.0.107 are %q", got)
	}
}

// TestUpdateNotesSource trims the feed's notes, leaving the rest of the
// manifest as published.
func TestUpdateNotesSource(t *testing.T) {
	var served string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/manifest.json":
			io.WriteString(w, served)
		case "/archive.tar.gz":
			io.WriteString(w, "archive")
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	served = `{"version":"0.0.108","notes":"` + strings.ReplaceAll(cumulativeNotes, "\n", `\n`) + `","url":"` + srv.URL + `/archive.tar.gz","signature":"sig"}`
	src := updateNotesSource{manifestURL: srv.URL + "/manifest.json"}

	body, err := src.Manifest(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(body)
	body.Close()
	if err != nil {
		t.Fatal(err)
	}
	var manifest struct {
		Version   string `json:"version"`
		Notes     string `json:"notes"`
		URL       string `json:"url"`
		Signature string `json:"signature"`
	}
	if err := json.Unmarshal(data, &manifest); err != nil {
		t.Fatal(err)
	}
	if manifest.Version != "0.0.108" || manifest.Signature != "sig" || manifest.URL != srv.URL+"/archive.tar.gz" {
		t.Fatalf("manifest changed beyond its notes: %+v", manifest)
	}
	// The test binary runs as a development build, whose version is not a
	// release; every section is newer than it, so all of them stay.
	if !strings.Contains(manifest.Notes, "### 0.0.108") {
		t.Fatalf("notes are %q", manifest.Notes)
	}

	archive, err := src.Open(context.Background(), manifest.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer archive.Close()
	if got, _ := io.ReadAll(archive); string(got) != "archive" {
		t.Fatalf("archive is %q", got)
	}
}

// TestNewestReleaseTag picks the newest release of the feed by version, not
// the newest the feed happens to list first, and orders pre-release suffixes
// numerically. A beta build of 0.1.0 is newer than the 0.0.194 release, and
// beta.10 is newer than beta.9.
func TestNewestReleaseTag(t *testing.T) {
	tests := []struct {
		name    string
		entries []string
		want    string
	}{
		{
			name:    "a beta of the next version is newer than the release",
			entries: []string{"v0.0.194", "v0.1.0-beta.1"},
			want:    "v0.1.0-beta.1",
		},
		{
			name:    "beta.10 comes after beta.9",
			entries: []string{"v0.1.0-beta.9", "v0.1.0-beta.10"},
			want:    "v0.1.0-beta.10",
		},
		{
			name:    "a settled release beats its own beta",
			entries: []string{"v0.1.0-beta.3", "v0.1.0"},
			want:    "v0.1.0",
		},
		{
			name:    "entries that name no version are skipped",
			entries: []string{"Release notes", "v0.0.194", "Changelog"},
			want:    "v0.0.194",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var feed strings.Builder
			feed.WriteString(`<?xml version="1.0" encoding="UTF-8"?><feed xmlns="http://www.w3.org/2005/Atom">`)
			for _, e := range tt.entries {
				feed.WriteString("<entry><title>" + e + "</title></entry>")
			}
			feed.WriteString("</feed>")
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				io.WriteString(w, feed.String())
			}))
			defer srv.Close()

			got, err := newestReleaseTag(context.Background(), srv.URL)
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Fatalf("newest tag is %q, want %q", got, tt.want)
			}
		})
	}
}

// TestUpdateNotesSourceBeta reads the manifest of the newest release of all
// when the beta channel is on: the latest release is always a stable one,
// and a beta is never it.
func TestUpdateNotesSourceBeta(t *testing.T) {
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.Path)
		switch r.URL.Path {
		case "/releases.atom":
			io.WriteString(w, `<feed><entry><title>v0.0.194</title></entry><entry><title>v0.1.0-beta.1</title></entry></feed>`)
		case "/releases/download/v0.1.0-beta.1/update-darwin-arm64.json":
			io.WriteString(w, `{"version":"0.1.0-beta.1","notes":"### 0.1.0-beta.1\n\n- 测试版。"}`)
		case "/releases/latest/download/update-darwin-arm64.json":
			io.WriteString(w, `{"version":"0.0.194","notes":"### 0.0.194\n\n- 正式版。"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	src := updateNotesSource{
		manifestURL: srv.URL + "/releases/latest/download/update-darwin-arm64.json",
		atomURL:     srv.URL + "/releases.atom",
	}
	body, err := src.Manifest(context.Background(), true)
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(body)
	body.Close()
	if err != nil {
		t.Fatal(err)
	}
	var manifest struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(data, &manifest); err != nil {
		t.Fatal(err)
	}
	if manifest.Version != "0.1.0-beta.1" {
		t.Fatalf("beta channel read the manifest of %q, want the beta", manifest.Version)
	}
	// The settled channel still reads the latest release.
	body, err = src.Manifest(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.NewDecoder(body).Decode(&manifest); err != nil {
		t.Fatal(err)
	}
	body.Close()
	if manifest.Version != "0.0.194" {
		t.Fatalf("settled channel read the manifest of %q, want the release", manifest.Version)
	}
	if len(asked) != 3 || asked[0] != "/releases.atom" || asked[2] != "/releases/latest/download/update-darwin-arm64.json" {
		t.Fatalf("requests are %v", asked)
	}
}

// TestNewestStableTagKeepsToItsLine: the way back reads the 0.0.x line
// only, so the newest of it is found even with 0.1.0 and its betas above it
// in the feed.
func TestNewestStableTagKeepsToItsLine(t *testing.T) {
	feed := `<feed>` +
		`<entry><title>v0.1.0-beta.8</title><link href="https://example/releases/tag/v0.1.0-beta.8"/></entry>` +
		`<entry><title>v0.1.0</title><link href="https://example/releases/tag/v0.1.0"/></entry>` +
		`<entry><title>v0.0.199</title><link href="https://example/releases/tag/v0.0.199"/></entry>` +
		`<entry><title>v0.0.198</title><link href="https://example/releases/tag/v0.0.198"/></entry>` +
		`</feed>`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, feed)
	}))
	defer srv.Close()

	got, err := newestStableTag(context.Background(), srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	if got != "v0.0.199" {
		t.Fatalf("newest stable tag is %q, want v0.0.199", got)
	}
}
