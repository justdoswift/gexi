package main

import (
	"net/netip"
	"testing"

	"tailscale.com/ipn/ipnstate"
	"tailscale.com/types/key"
)

// statusWith builds the part of a status the peer list reads: this Mac and
// the peers, each with a DNS name and one address.
func statusWith(self *ipnstate.PeerStatus, peers ...*ipnstate.PeerStatus) *ipnstate.Status {
	m := map[key.NodePublic]*ipnstate.PeerStatus{}
	for _, p := range peers {
		m[key.NewNode().Public()] = p
	}
	return &ipnstate.Status{BackendState: "Running", Self: self, Peer: m, TailscaleIPs: self.TailscaleIPs}
}

func peer(dns, host, ip string, online bool) *ipnstate.PeerStatus {
	return &ipnstate.PeerStatus{
		DNSName: dns, HostName: host, Online: online,
		TailscaleIPs: []netip.Addr{netip.MustParseAddr(ip)},
	}
}

// TestTailnetPeersList: the list offers this Mac first by its short name,
// online Macs before offline ones, and excludes a device shared in from
// another tailnet. Addresses carry the remote port the link dials.
func TestTailnetPeersList(t *testing.T) {
	st := statusWith(
		peer("mac-pro.tail1.ts.net.", "mac-pro", "100.64.0.1", true),
		peer("mac-mini.tail1.ts.net.", "mac-mini", "100.64.0.2", true),
		peer("asleep.tail1.ts.net.", "asleep", "100.64.0.3", false),
	)
	shared := peer("shared.tail1.ts.net.", "shared", "100.64.0.9", true)
	shared.ShareeNode = true
	st.Peer[key.NewNode().Public()] = shared

	peers := tailnetPeersOf(st)
	if len(peers) != 3 {
		t.Fatalf("peers = %d, want self + two own Macs (shared-in excluded): %+v", len(peers), peers)
	}
	if !peers[0].Self || peers[0].Name != "mac-pro" {
		t.Fatalf("first peer = %+v, want this Mac", peers[0])
	}
	if peers[1].Name != "mac-mini" || !peers[1].Online {
		t.Fatalf("second peer = %+v, want the online mac-mini", peers[1])
	}
	if peers[2].Name != "asleep" || peers[2].Online {
		t.Fatalf("third peer = %+v, want the offline one kept", peers[2])
	}
	if peers[1].Address != "100.64.0.2:47823" {
		t.Fatalf("address = %q, want the IPv4 with the remote port", peers[1].Address)
	}
	if got := tailscaleAddressFor(peers, "mac-mini"); got != "100.64.0.2:47823" {
		t.Fatalf("tailscaleAddressFor = %q", got)
	}
	if got := tailscaleAddressFor(peers, "unknown"); got != "" {
		t.Fatalf("tailscaleAddressFor(unknown) = %q, want empty", got)
	}
	// This Mac is never resolved as a host to dial.
	if got := tailscaleAddressFor(peers, "mac-pro"); got != "" {
		t.Fatalf("this Mac resolved to %q, want empty", got)
	}
}

// TestTailnetAddressForRenamedHost: a Mac the user renamed here is still
// found by the tailnet name it was paired under, and one paired over the
// LAN falls back to the name it was given.
func TestTailnetAddressForRenamedHost(t *testing.T) {
	st := statusWith(
		peer("pro.t.ts.net.", "pro", "100.64.0.1", true),
		peer("mac-mini.t.ts.net.", "mac-mini", "100.64.0.2", true),
	)
	peers := tailnetPeersOf(st)

	renamed := remoteHost{Name: "Studio Mac", Tailnet: "mac-mini", Address: "192.168.1.20:47823"}
	if got := tailscaleAddressFor(peers, renamed.Tailnet); got != "100.64.0.2:47823" {
		t.Fatalf("renamed host resolved to %q, want its tailnet address", got)
	}
	lan := remoteHost{Name: "mac-mini", Address: "192.168.1.20:47823"}
	if got := tailscaleAddressFor(peers, lan.Name); got != "100.64.0.2:47823" {
		t.Fatalf("LAN host resolved to %q, want its tailnet address", got)
	}
}

// TestTailscaleShortName: the FQDN a status reports becomes the name the
// user sees, and a nameless peer falls back to its host name.
func TestTailscaleShortName(t *testing.T) {
	if got := tailscaleShortName("mac-mini.tailnet-abc.ts.net.", ""); got != "mac-mini" {
		t.Fatalf("short name = %q, want mac-mini", got)
	}
	if got := tailscaleShortName("", "bare-host"); got != "bare-host" {
		t.Fatalf("nameless peer = %q, want its host name", got)
	}
	if got := tailscaleShortName("  ", ""); got != "" {
		t.Fatalf("empty name = %q, want empty", got)
	}
}

// TestTailnetPeersSkipIPv6Only: a peer with only an IPv6 address still gets
// an address, because that is the only way to reach it.
func TestTailnetPeersSkipIPv6Only(t *testing.T) {
	self := peer("pro.t.ts.net.", "pro", "100.64.0.1", true)
	only6 := &ipnstate.PeerStatus{
		DNSName: "v6only.t.ts.net.", HostName: "v6only", Online: true,
		TailscaleIPs: []netip.Addr{netip.MustParseAddr("fd7a::5")},
	}
	peers := tailnetPeersOf(statusWith(self, only6))
	if len(peers) != 2 {
		t.Fatalf("peers = %+v, want this Mac and the IPv6-only peer", peers)
	}
	if peers[1].Address != "[fd7a::5]:47823" {
		t.Fatalf("IPv6 address = %q", peers[1].Address)
	}
}
