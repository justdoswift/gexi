package main

import (
	"net"
	"sort"
	"strconv"
	"strings"
	"time"

	"tailscale.com/ipn/ipnstate"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/justdoswift/gexi/locales"
)

// The tailnet is how two Macs reach each other outside one Wi-Fi: every
// device joins the user's tailnet, gets an address that never changes, and
// the link between them is WireGuard. There is no relay of our own and no
// port forward.
//
// gexi joins it itself, through the tsnet node in tailnet_node.go, so the
// user does not install Tailscale.app or sign the system in twice: the node
// is part of the app, has its own key under the app's user data, and is
// signed in through one link. The peers below are that node's view of the
// tailnet.

// tailscalePeerHost is one device the add dialog could offer.
type tailscalePeerHost struct {
	Name    string
	Address string
	Online  bool
	// Self is this Mac, which is listed so the user can see the tailnet is
	// up but cannot be added to itself.
	Self bool
}

// tailnetPeers lists the tailnet's devices as of the last read, this Mac
// first. Only a running node has addresses to offer.
func (w *workspace) tailnetPeers() []tailscalePeerHost {
	if w == nil || w.tailnet == nil {
		return nil
	}
	w.refreshTailnetIfStale()
	return w.tailnet.hosts()
}

// tailnetPeersOf lists the peers of one status, this Mac first. It is the
// part worth testing on its own: which devices are offered, by which name
// and at which address.
func tailnetPeersOf(st *ipnstate.Status) []tailscalePeerHost {
	if st == nil {
		return nil
	}
	hosts := []tailscalePeerHost{}
	add := func(name, dns string, ips []net.IP, online bool, self bool) {
		name = tailscaleShortName(dns, name)
		if name == "" {
			return
		}
		addr := ""
		// IPv4 first: it is what a bare host:port can carry, and what the
		// rest of the app's addresses look like.
		for _, ip := range ips {
			if ip.To4() != nil {
				addr = ip.String()
				break
			}
		}
		if addr == "" && len(ips) > 0 {
			addr = ips[0].String()
		}
		if addr == "" {
			return
		}
		hosts = append(hosts, tailscalePeerHost{
			Name:    name,
			Address: net.JoinHostPort(addr, strconv.Itoa(remotePort)),
			Online:  online,
			Self:    self,
		})
	}
	if st.Self != nil {
		add(st.Self.HostName, st.Self.DNSName, addrsOf(st.Self.TailscaleIPs), true, true)
	}
	peers := peerViews(st.Peer)
	sort.Slice(peers, func(i, j int) bool {
		if peers[i].Online != peers[j].Online {
			return peers[i].Online
		}
		return peers[i].HostName < peers[j].HostName
	})
	for _, p := range peers {
		add(p.HostName, p.DNSName, p.IPs, p.Online, false)
	}
	return hosts
}

// tailscaleShortName turns the FQDN a status reports into the short name a
// user recognises: `mac-mini.tailnet-abc.ts.net.` becomes `mac-mini`.
func tailscaleShortName(dns, fallback string) string {
	dns = strings.TrimSuffix(strings.TrimSpace(dns), ".")
	if dns == "" {
		return fallback
	}
	if i := strings.IndexByte(dns, '.'); i > 0 {
		return dns[:i]
	}
	return dns
}

// tailscaleAddressFor is the address a saved host is reached at over the
// tailnet, and "" when the host is not on it. A host saved before the node
// existed kept its LAN address; matching by name lets the link move to the
// tailnet address once both Macs are in the same tailnet, without pairing
// again.
func tailscaleAddressFor(hosts []tailscalePeerHost, hostName string) string {
	want := strings.ToLower(strings.TrimSpace(hostName))
	if want == "" {
		return ""
	}
	for _, peer := range hosts {
		if peer.Self {
			continue
		}
		if strings.ToLower(peer.Name) == want {
			return peer.Address
		}
	}
	return ""
}

// refreshTailnet reads the node's state off the main thread and repaints the
// pages that show it. Concurrent refreshes collapse into one.
func (w *workspace) refreshTailnet() {
	if w.tailnetBusy {
		return
	}
	w.tailnetBusy = true
	n := w.tailnet
	go func() {
		var errStr string
		if n == nil {
			errStr = string(errTailscaleOff)
		} else {
			n.refresh()
			if snap := n.snapshot(); snap.Err != "" {
				errStr = snap.Err
			}
		}
		w.onMain(func() {
			w.tailnetBusy = false
			w.tailnetAt = time.Now()
			w.tailnetErr = errStr
			w.invalidateSettings()
			w.invalidate()
		})
	}()
}

// refreshTailnetIfStale asks for a read when the last one is old. Every
// draw of the page reaches here, so a node that came up while the page was
// open fills the list without the user pressing Refresh.
func (w *workspace) refreshTailnetIfStale() {
	if time.Since(w.tailnetAt) > 10*time.Second {
		w.refreshTailnet()
	}
}

// tailnetState is the one line the page says about the node: connected, or
// what it is waiting for.
func (w *workspace) tailnetState() (string, bool) {
	// No node yet either means remote access is off, or that it was just
	// turned on and the node is still being made. Both read as waiting,
	// not as a node the user has to sign in to.
	if w == nil || w.tailnet == nil {
		return locales.SettingsTailnetStarting(), false
	}
	w.refreshTailnetIfStale()
	snap := w.tailnet.snapshot()
	if snap.Err != "" {
		return locales.SettingsTailnetFailed(snap.Err), false
	}
	switch snap.State {
	case "Running":
		return locales.SettingsTailnetOn(), true
	case "NeedsLogin", "NoState":
		return locales.SettingsTailnetLoggedOut(), false
	case "Starting":
		return locales.SettingsTailnetStarting(), false
	case "Stopped":
		return locales.SettingsTailnetStopped(), false
	}
	return locales.SettingsTailnetStarting(), false
}

// addTailnetHost pairs with a peer and adds it, off the main thread like
// submitHost. The pairing code is still asked for: the tailnet proves which
// device it is, not that the person at this Mac may drive it.
func (w *workspace) addTailnetHost(peer tailscalePeerHost) {
	if peer.Self || w.hostBusy {
		return
	}
	// One click: the node is the credential, so there is nothing to ask.
	w.hostName = peer.Name
	w.hostAddr = peer.Address
	w.hostCode = ""
	w.hostNeedsCode = false
	w.hostErr = ""
	w.submitHost()
}

// tailnetAddressFor is where a saved host answers over the tailnet: the
// name it was paired under, or failing that the name the user gave it, so a
// host added over the LAN keeps working once both Macs are on the tailnet,
// without pairing again.
func (w *workspace) tailnetAddressFor(host remoteHost) string {
	if w == nil || w.tailnet == nil {
		return ""
	}
	hosts := w.tailnet.hosts()
	if len(hosts) == 0 {
		return ""
	}
	if name := strings.TrimSpace(host.Tailnet); name != "" {
		if addr := tailscaleAddressFor(hosts, name); addr != "" {
			return addr
		}
	}
	if name := strings.TrimSpace(host.Name); name != "" {
		return tailscaleAddressFor(hosts, name)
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
	for _, peer := range w.tailnetPeers() {
		if peer.Address == addr {
			return peer.Name
		}
	}
	return ""
}

// tailnetRow is one line in the This Mac card: whether the app is on the
// tailnet, the address it answers at there, and the one action left — sign
// in, while nobody has.
func (w *workspace) tailnetRow(tk tokens) {
	snap := tailnetSnapshotOf(w.tailnet)
	state, on := w.tailnetState()
	ui.Row().Style(s.Padding(10, 16, 10, 16), s.Gap(12)).Children(func() {
		ui.Column().Style(s.Gap(2), s.Width(s.Fill)).Children(func() {
			ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
				dot := tk.Waiting
				if on {
					dot = tk.Working
				}
				ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.Background(dot), s.NoShrink(true), s.Margin(5, 0, 0, 0))
				ui.Text(locales.SettingsTailnet()).Style(s.FontSize(13), s.TextColor(tk.Foreground))
				ui.Text(state).Style(s.FontSize(11), s.TextColor(tk.MutedForeground))
			})
			// The tailnet address is what the other Mac dials when the two
			// are not on one Wi-Fi, so it is shown the way the LAN one is.
			switch {
			case snap.IP != "":
				ui.Text(snap.IP).Style(s.Font("SF Mono, Menlo, monospace"), s.FontSize(11), s.TextColor(tk.MutedForeground), s.SingleLine(true))
			case !on && snap.URL == "":
				ui.Text(locales.SettingsRemoteTailnetDetail()).Style(s.FontSize(11), s.TextColor(tk.MutedForeground))
			}
		})
		ui.Spacer()
		if w.tailnetBusy {
			ui.Spinner().Style(s.FontSize(11), s.TextColor(tk.MutedForeground))
		} else if !on && snap.State != "Starting" {
			outlineButton(tk, locales.SettingsTailnetSignIn(), func() {
				w.tailnetLogin()
			})
		}
	})
}

// tailnetLogin is the one place that asks control for a sign-in link. It is
// never called on a hint: a node nobody signs in to would otherwise sit on
// the account as a pending device after every launch.
func (w *workspace) tailnetLogin() {
	n := w.tailnet
	if n == nil {
		w.remoteErr = string(errTailscaleOff)
		w.invalidateSettings()
		return
	}
	go func() {
		err := n.login()
		w.onMain(func() {
			if err != nil {
				w.remoteErr = err.Error()
			}
			w.tailnetAt = time.Time{}
			w.refreshTailnet()
			w.invalidateSettings()
		})
	}()
}

// startTailnet brings the node up when remote access is on. It is called
// once at launch and whenever the user turns remote access on.
func (w *workspace) startTailnet() {
	if w.tailnet != nil || !w.tailnetNeeded() {
		return
	}
	n := newTailnetNode(tailnetStateDir())
	n.onChange = func() {
		w.onMain(func() {
			w.tailnetAt = time.Time{}
			w.invalidateSettings()
			// The node may have just come up, which is when there is an
			// address to serve on.
			w.serveTailnet()
		})
	}
	w.tailnet = n
	setTailnetDialer(n)
	go func() {
		n.start()
		w.onMain(func() {
			w.tailnetAt = time.Time{}
			w.refreshTailnet()
			w.serveTailnet()
			w.invalidateSettings()
		})
	}()
}

// tailnetNeeded reports whether this Mac has a reason to be on the tailnet:
// it may be reached, it reaches another Mac, or the add dialog is open and
// wants the list. Driving another Mac needs a node of this Mac's own, which
// is why this is not the same switch as "allow other devices".
func (w *workspace) tailnetNeeded() bool {
	return w.settings.RemoteEnabled || len(w.settings.RemoteHosts) > 0 || w.hostOpen
}

// stopTailnet closes the node when nothing needs it.
func (w *workspace) stopTailnet() {
	if w.tailnet == nil {
		return
	}
	setTailnetDialer(nil)
	w.tailnet.close()
	w.tailnet = nil
	w.tailnetAt = time.Time{}
	w.tailnetErr = ""
}

// tailnetSnapshotOf is the node's snapshot, or an empty one with the node
// off, so every caller reads the same shape.
func tailnetSnapshotOf(n *tailnetNode) tailnetSnapshot {
	if n == nil {
		return tailnetSnapshot{}
	}
	return n.snapshot()
}

type tailscaleError string

func (e tailscaleError) Error() string { return string(e) }

const errTailscaleOff = tailscaleError("remote access is off")
