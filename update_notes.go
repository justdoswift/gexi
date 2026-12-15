package main

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/egoist/mygo"
)

// updateManifestURL is the manifest `mygo build -upload` publishes for this
// platform: the latest release of the repository in mygo.json's updates.
const updateManifestURL = "https://github.com/justdoswift/gexi/releases/latest/download/update-darwin-arm64.json"

// updateAtomURL is the repository's releases feed. The latest release of a
// repository is always a stable one, so the beta channel reads the feed to
// find the newest release among the pre-releases too. The feed is served
// without the API's rate limit, which a check every minute would exceed.
const updateAtomURL = "https://github.com/justdoswift/gexi/releases.atom"

// updateNotesSource serves the feed as it is published, with the release
// notes cut to the versions after the one running.
//
// The manifest's notes hold every version's section (RELEASE_NOTES.md), so
// an app that updates from an older release can show what it skipped, not
// only the newest version. The window has no way to trim them itself, and
// the manifest is static, so the trim has to happen here, where the running
// version is known.
type updateNotesSource struct {
	manifestURL string
	// atomURL is the releases feed read for the beta channel; "" reads the
	// manifest's release as it is.
	atomURL string
}

func (s updateNotesSource) Manifest(ctx context.Context, pre bool) (io.ReadCloser, error) {
	url := s.manifestURL
	if pre && s.atomURL != "" {
		// A pre-release is never the latest release, so a beta reads the
		// newest tag of all and its manifest. A feed that cannot be read
		// leaves the latest stable manifest, which a run on a beta finds
		// older than itself and so never offers.
		if tag, err := newestReleaseTag(ctx, s.atomURL); err == nil {
			// /releases/latest/download/<asset> is
			// /releases/download/<tag>/<asset> for a version named.
			url = strings.Replace(url, "/releases/latest/download/", "/releases/download/"+tag+"/", 1)
		}
	}
	body, err := s.get(ctx, url)
	if err != nil {
		return nil, err
	}
	defer body.Close()
	data, err := io.ReadAll(io.LimitReader(body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("reading the update manifest: %w", err)
	}
	var manifest map[string]json.RawMessage
	if err := json.Unmarshal(data, &manifest); err != nil {
		return nil, fmt.Errorf("reading the update manifest: %w", err)
	}
	var notes string
	if raw, ok := manifest["notes"]; ok {
		if err := json.Unmarshal(raw, &notes); err != nil {
			return nil, fmt.Errorf("reading the update notes: %w", err)
		}
	}
	trimmed := notesSince(notes, mygo.App.Version())
	if trimmed == notes {
		return io.NopCloser(bytes.NewReader(data)), nil
	}
	raw, err := json.Marshal(trimmed)
	if err != nil {
		return nil, err
	}
	manifest["notes"] = raw
	out, err := json.Marshal(manifest)
	if err != nil {
		return nil, err
	}
	return io.NopCloser(bytes.NewReader(out)), nil
}

// newestReleaseTag returns the tag of the newest release in a repository's
// releases feed, a pre-release or not.
func newestReleaseTag(ctx context.Context, atomURL string) (string, error) {
	return newestTagMatching(ctx, atomURL, nil)
}

// newestStableTag returns the tag of the newest release of the 0.0.x line in
// a repository's releases feed. A beta goes back to that line, and the
// newest of it moves as releases are published, so it is read rather than
// named: a beta that named one went back to it after a newer one shipped.
func newestStableTag(ctx context.Context, atomURL string) (string, error) {
	return newestTagMatching(ctx, atomURL, func(v string) bool { return strings.HasPrefix(v, "0.0.") })
}

// newestTagMatching returns the newest tag of the feed whose version, as
// "0.0.199", keep accepts; nil keep takes any.
//
// The feed lists the newest releases first, so a version published after
// the ones it shows is not looked for.
func newestTagMatching(ctx context.Context, atomURL string, keep func(version string) bool) (string, error) {
	body, err := http.NewRequestWithContext(ctx, http.MethodGet, atomURL, nil)
	if err != nil {
		return "", err
	}
	resp, err := http.DefaultClient.Do(body)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("%s: %s", atomURL, resp.Status)
	}
	var feed struct {
		Entries []struct {
			Title string `xml:"title"`
			Links []struct {
				Href string `xml:"href,attr"`
			} `xml:"link"`
		} `xml:"entry"`
	}
	if err := xml.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&feed); err != nil {
		return "", fmt.Errorf("reading %s: %w", atomURL, err)
	}
	best, bestVersion := "", ""
	for _, e := range feed.Entries {
		// The tag, from the entry's link: a release's title is its name,
		// which mygo sets from the commit, as "v0.1.0-beta.4: Move to …".
		tag := strings.TrimSpace(e.Title)
		for _, l := range e.Links {
			if i := strings.LastIndex(l.Href, "/releases/tag/"); i >= 0 {
				tag = strings.TrimSpace(l.Href[i+len("/releases/tag/"):])
				break
			}
		}
		v := strings.TrimPrefix(tag, "v")
		if v == "" || v[0] < '0' || v[0] > '9' || !strings.Contains(v, ".") {
			continue
		}
		if keep != nil && !keep(v) {
			continue
		}
		if best == "" || versionNewer(v, bestVersion) {
			best, bestVersion = tag, v
		}
	}
	if best == "" {
		return "", fmt.Errorf("%s lists no release", atomURL)
	}
	return best, nil
}

func (s updateNotesSource) Open(ctx context.Context, url string) (io.ReadCloser, error) {
	return s.get(ctx, url)
}

func (s updateNotesSource) get(ctx context.Context, url string) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("%s: %s", url, resp.Status)
	}
	return resp.Body, nil
}

// notesSince returns the sections of notes that are newer than current.
// Sections start at a "### <version>" heading, the form release-notes.sh
// writes. Notes without such headings are returned as they are, which keeps
// releases published before the cumulative notes readable.
func notesSince(notes, current string) string {
	lines := strings.Split(notes, "\n")
	sections, heading := 0, -1
	for i, line := range lines {
		if _, ok := sectionVersion(line); ok {
			sections++
			if heading < 0 && sectionVersionIsNewer(line, current) {
				heading = i
			}
		}
	}
	if sections == 0 {
		return notes
	}
	if heading < 0 {
		return ""
	}
	var out []string
	for _, line := range lines[heading:] {
		if v, ok := sectionVersion(line); ok && !versionNewer(v, current) {
			break
		}
		out = append(out, line)
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

func sectionVersionIsNewer(line, current string) bool {
	v, ok := sectionVersion(line)
	return ok && versionNewer(v, current)
}

// sectionVersion returns the version of a "### <version>" heading, if the
// line is one: "$ ### 0.0.107", or "### [0.0.107] - date" as Keep a
// Changelog writes it.
func sectionVersion(line string) (string, bool) {
	rest, ok := strings.CutPrefix(line, "### ")
	if !ok {
		return "", false
	}
	v := strings.TrimSpace(rest)
	v = strings.TrimPrefix(v, "[")
	if i := strings.IndexAny(v, "] \t"); i >= 0 {
		v = v[:i]
	}
	v = strings.TrimPrefix(v, "v")
	if v == "" || v[0] < '0' || v[0] > '9' || !strings.Contains(v, ".") {
		return "", false
	}
	for _, r := range v {
		switch {
		case r >= '0' && r <= '9', r == '.', r == '-', r == '+':
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z':
		default:
			return "", false
		}
	}
	return v, true
}
