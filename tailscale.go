package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/justdoswift/gexi/locales"
)

// Tailscale is how two Macs reach each other outside one Wi-Fi: every device
// joins the user's tailnet, gets an address that never changes, and the link
// between them is WireGuard. There is no relay of our own, no port forward
// and no certificate to pin, so a paired Mac is reached at its tailnet name
// wherever it is.
//
// gexi only reads what `tailscale status` already knows: which peers are
// online, their names and addresses. It never runs `tailscale up` and never
// touches the user's tailnet config.

// tailscalePeer is one device on the tailnet, as `tailscale status --json`
// reports it.
type tailscalePeer struct {
	DNSName      string   `json:"DNSName"`
	HostName     string   `json:"HostName"`
	TailscaleIPs []string `json:"TailscaleIPs"`
	Online       bool     `json:"Online"`
	OS           string   `json:"OS"`
	ExitNode     bool     `json:"ExitNode"`
	// ShareeNode marks a device shared in from another tailnet, which is
	// not the user's own Mac and is not offered as one.
	ShareeNode bool `json:"ShareeNode"`
}

// tailscaleStatus is the part of `tailscale status --json` gexi reads.
type tailscaleStatus struct {
	BackendState string          `json:"BackendState"`
	Self         tailscalePeer   `json:"Self"`
	Peer         []tailscalePeer `json:"Peer"`
	// User maps a user id to the account that owns a peer, which is how a
	// shared-in device is told apart from the user's own.
	User map[string]struct {
		LoginName string `json:"LoginName"`
	} `json:"User"`
}

// tailscalePeerHost is one device gexi could add, as the settings page and
// the add dialog list it.
type tailscalePeerHost struct {
	Name    string
	Address string
	Online  bool
	// Self is this Mac, which is listed so the user can see the tailnet is
	// up but cannot be added to itself.
	Self bool
}

// tailscalePath is where the CLI lives. The App Store build keeps it inside
// the app bundle; Homebrew and the standalone build link it into /usr/local.
//
// The Homebrew cask also leaves a shell wrapper in /usr/local/bin that execs
// the app's binary. Uninstalling the app leaves that wrapper behind, and it
// then fails with "no such file" — which would read as a broken tailnet
// rather than as Tailscale not being installed. A wrapper whose target is
// gone is skipped, so the page can say what is really wrong.
func tailscalePath() string {
	if p := strings.TrimSpace(os.Getenv("GEXI_TAILSCALE")); p != "" {
		return p
	}
	candidates := []string{
		"/Applications/Tailscale.app/Contents/MacOS/Tailscale",
		"/usr/local/bin/tailscale",
		"/opt/homebrew/bin/tailscale",
	}
	for _, p := range candidates {
		if !usableTailscaleBinary(p) {
			continue
		}
		return p
	}
	return ""
}

// usableTailscaleBinary reports whether p runs as the CLI. A shell wrapper
// counts only when the program it execs is still there.
func usableTailscaleBinary(p string) bool {
	st, err := os.Stat(p)
	if err != nil || st.IsDir() {
		return false
	}
	data, err := os.ReadFile(p)
	if err != nil || !bytes.HasPrefix(data, []byte("#!")) {
		return true // a real binary
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		// The first non-comment line of the wrapper is the program it runs.
		target := strings.Fields(line)[0]
		if strings.HasPrefix(target, "/") {
			if st, err := os.Stat(target); err != nil || st.IsDir() {
				return false
			}
		}
		break
	}
	return true
}

// tailscaleStatusOf reads the tailnet's state. A missing CLI, a stopped
// daemon and a logged-out tailnet all come back as an error the page shows
// as "not connected" rather than as an empty list, so the two read apart.
func tailscaleStatusOf(ctx context.Context) (tailscaleStatus, error) {
	var st tailscaleStatus
	bin := tailscalePath()
	if bin == "" {
		return st, errTailscaleMissing
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, bin, "status", "--json").Output()
	if err != nil {
		// The CLI answers with the daemon's state and exits 1 when it is
		// stopped or signed out, and its JSON is the useful part: a stopped
		// tailnet is a state to show, not a read that failed.
		if len(out) > 0 && json.Unmarshal(out, &st) == nil && st.BackendState != "" {
			if st.BackendState == "NoState" || st.BackendState == "NeedsLogin" {
				return st, errTailscaleLoggedOut
			}
			return st, nil
		}
		return st, errTailscaleStopped
	}
	if err := json.Unmarshal(out, &st); err != nil {
		return st, err
	}
	return st, nil
}

type tailscaleError string

func (e tailscaleError) Error() string { return string(e) }

const (
	errTailscaleMissing   = tailscaleError("Tailscale is not installed")
	errTailscaleStopped   = tailscaleError("Tailscale is not running")
	errTailscaleLoggedOut = tailscaleError("Tailscale is not signed in")
)

// running reports whether the daemon has a tailnet session. Only a running
// tailnet has addresses to offer.
func (s tailscaleStatus) running() bool {
	return s.BackendState == "Running"
}

// peers lists the devices that could be added, this Mac first. An offline
// peer is kept: a laptop that is asleep now is still a Mac the user wants in
// the list, and pairing it fails with a plain "unreachable" instead of the
// row disappearing.
func (s tailscaleStatus) peers() []tailscalePeerHost {
	out := []tailscalePeerHost{}
	add := func(p tailscalePeer, self bool) {
		if p.ShareeNode {
			return
		}
		name := tailscaleShortName(p.DNSName)
		if name == "" {
			name = p.HostName
		}
		if name == "" {
			return
		}
		addr := ""
		// IPv4 first: it is what a bare host:port can carry, and what the
		// rest of the app's addresses look like.
		for _, ip := range p.TailscaleIPs {
			if net.ParseIP(ip) != nil && strings.Count(ip, ".") == 3 {
				addr = ip
				break
			}
		}
		if addr == "" && len(p.TailscaleIPs) > 0 {
			addr = p.TailscaleIPs[0]
		}
		if addr == "" {
			return
		}
		out = append(out, tailscalePeerHost{
			Name:    name,
			Address: net.JoinHostPort(addr, strconv.Itoa(remotePort)),
			Online:  self || p.Online,
			Self:    self,
		})
	}
	add(s.Self, true)
	peers := append([]tailscalePeer(nil), s.Peer...)
	sort.Slice(peers, func(i, j int) bool {
		if peers[i].Online != peers[j].Online {
			return peers[i].Online
		}
		return peers[i].HostName < peers[j].HostName
	})
	for _, p := range peers {
		add(p, false)
	}
	return out
}

// tailscaleShortName turns the FQDN `tailscale status` reports into the
// short name a user recognises: `mac-mini.tailnet-abc.ts.net.` becomes
// `mac-mini`.
func tailscaleShortName(dns string) string {
	dns = strings.TrimSuffix(strings.TrimSpace(dns), ".")
	if dns == "" {
		return ""
	}
	if i := strings.IndexByte(dns, '.'); i > 0 {
		return dns[:i]
	}
	return dns
}

// tailscaleAddressFor is the address a saved host is reached at over the
// tailnet, and "" when the host is not on it. A host saved before Tailscale
// kept its LAN address; matching by name lets the link move to the tailnet
// address once both Macs are in the same tailnet, without pairing again.
func tailscaleAddressFor(st tailscaleStatus, hostName string) string {
	want := strings.ToLower(strings.TrimSpace(hostName))
	if want == "" {
		return ""
	}
	for _, peer := range st.peers() {
		if strings.ToLower(peer.Name) == want {
			return peer.Address
		}
	}
	return ""
}

// refreshTailnet reads the tailnet off the main thread and repaints the
// pages that show it. Concurrent refreshes collapse into one.
func (w *workspace) refreshTailnet() {
	if w.tailnetBusy {
		return
	}
	w.tailnetBusy = true
	go func() {
		st, err := tailscaleStatusOf(context.Background())
		w.onMain(func() {
			w.tailnetBusy = false
			w.tailnet, w.tailnetAt = st, time.Now()
			w.tailnetErr = ""
			if err != nil {
				w.tailnetErr = err.Error()
			}
			w.invalidateSettings()
			w.invalidate()
		})
	}()
}

// refreshTailnetIfStale asks for a read when the last one is old. Every
// surface that shows the tailnet calls it, so opening Settings is what keeps
// the list current without a timer — and a page that only has the state line
// still learns why the tailnet is down.
func (w *workspace) refreshTailnetIfStale() {
	if time.Since(w.tailnetAt) > 10*time.Second {
		w.refreshTailnet()
	}
}

// tailnetPeers is the tailnet's devices, as of the last read.
func (w *workspace) tailnetPeers() []tailscalePeerHost {
	w.refreshTailnetIfStale()
	return w.tailnet.peers()
}

// tailnetState is the one line the page says about the tailnet: connected,
// or why it is not.
func (w *workspace) tailnetState() (string, bool) {
	w.refreshTailnetIfStale()
	if w.tailnetErr != "" {
		switch w.tailnetErr {
		case string(errTailscaleMissing):
			return locales.SettingsTailnetMissing(), false
		case string(errTailscaleLoggedOut):
			return locales.SettingsTailnetLoggedOut(), false
		case string(errTailscaleStopped):
			return locales.SettingsTailnetStopped(), false
		}
		return locales.SettingsTailnetFailed(w.tailnetErr), false
	}
	if w.tailnet.running() {
		return locales.SettingsTailnetOn(), true
	}
	return locales.SettingsTailnetOff(), false
}

// addTailnetHost pairs with a peer and adds it, off the main thread like
// submitHost. The pairing code is still asked for: the tailnet proves which
// device it is, not that the person at this Mac may drive it.
func (w *workspace) addTailnetHost(peer tailscalePeerHost) {
	if peer.Self || w.hostBusy {
		return
	}
	w.hostName = peer.Name
	w.hostAddr = peer.Address
	w.hostErr = ""
	w.hostOpen = true
	w.invalidate()
}

// tailnetSection is Settings › Remote › Tailscale: whether the tailnet is
// up, and the Macs on it that are not added yet. A Mac already added is left
// out: the list is what to add, not what is already there.
func (w *workspace) tailnetSection(c *ui.Context, tk tokens) {
	sectionLabel(c, tk, locales.SettingsTailnet())
	settingsCard(c, tk, func() {
		state, on := w.tailnetState()
		// The state line wraps rather than clipping: "not found, install it"
		// is the whole message, and a truncated one leaves the user with no
		// next step. The second line is the tailnet's benefit only while it
		// is up; when it is not, the state line already says what to do.
		ui.Row(c).Padding(10, 16, 10, 16).Gap(12).Children(func() {
			ui.Column(c).Gap(2).FillWidth().Children(func() {
				ui.Row(c).Gap(6).Children(func() {
					// The dot waits for the first read: a page drawn before
					// the check returns shows the title alone, not a red dot
					// on a tailnet that is fine.
					if state != "" {
						dot := tk.Waiting
						if on {
							dot = tk.Working
						}
						ui.Box(c).Width(6).Height(6).Radius(3).Background(dot).
							Shrink(0).Margin(5, 0, 0, 0)
						ui.Text(c, state).FontSize(13).TextColor(tk.Foreground)
					}
				})

			})
			ui.Spacer(c)
			if w.tailnetBusy {
				ui.Spinner(c).FontSize(11).TextColor(tk.MutedForeground)
			} else {
				outlineButton(c, tk, locales.SettingsTailnetRefresh(), func() {
					w.refreshTailnet()
				})
			}
		})
		if !on {
			return
		}
		added := map[string]bool{}
		for _, host := range w.settings.RemoteHosts {
			added[host.Address] = true
		}
		for _, peer := range w.tailnetPeers() {
			if peer.Self {
				continue
			}
			cardDivider(c, tk)
			entry := peer
			ui.Row(c).Padding(10, 16, 10, 16).Gap(12).Children(func() {
				ui.Column(c).Gap(1).FillWidth().Children(func() {
					ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
						ui.Text(c, entry.Name).FontSize(13).TextColor(tk.Foreground).SingleLine()
						if !entry.Online {
							ui.Text(c, locales.SettingsTailnetOffline()).FontSize(10).
								TextColor(tk.MutedForeground)
						}
					})
					ui.Text(c, entry.Address).FontSize(11).
						TextColor(tk.MutedForeground).SingleLine()
				})
				ui.Spacer(c)
				if added[entry.Address] {
					ui.Text(c, locales.SettingsTailnetAdded()).FontSize(11).
						TextColor(tk.MutedForeground)
				} else {
					outlineButton(c, tk, locales.SettingsTailnetAdd(), func() {
						w.addTailnetHost(entry)
					})
				}
			})
		}
	})
}

// tailnetAddressFor is where a saved host answers over the tailnet: the
// name it was paired under, or failing that the name the user gave it, so a
// host added over the LAN keeps working once both Macs are on the tailnet,
// without pairing again.
func (w *workspace) tailnetAddressFor(host remoteHost) string {
	if w == nil || !w.tailnet.running() {
		return ""
	}
	if name := strings.TrimSpace(host.Tailnet); name != "" {
		if addr := tailscaleAddressFor(w.tailnet, name); addr != "" {
			return addr
		}
	}
	if name := strings.TrimSpace(host.Name); name != "" {
		return tailscaleAddressFor(w.tailnet, name)
	}
	return ""
}

// tailnetNameFor is the tailnet name of the peer at addr, or "" when addr is
// not one of them. Pairing records it so the link can find the Mac again by
// name after its address changes.
func (w *workspace) tailnetNameFor(addr string) string {
	if w == nil {
		return ""
	}
	for _, peer := range w.tailnet.peers() {
		if peer.Address == addr {
			return peer.Name
		}
	}
	return ""
}
