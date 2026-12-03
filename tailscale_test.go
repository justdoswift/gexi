package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestTailscalePeersList(t *testing.T) {
	st := tailscaleStatus{
		BackendState: "Running",
		Self: tailscalePeer{
			DNSName: "mac-pro.tail1.ts.net.", HostName: "mac-pro",
			TailscaleIPs: []string{"100.64.0.1", "fd7a::1"}, Online: true,
		},
		Peer: []tailscalePeer{
			{DNSName: "mac-mini.tail1.ts.net.", HostName: "mac-mini",
				TailscaleIPs: []string{"100.64.0.2"}, Online: true},
			{DNSName: "asleep.tail1.ts.net.", HostName: "asleep",
				TailscaleIPs: []string{"100.64.0.3"}, Online: false},
			// A device shared in from another tailnet is not the user's Mac.
			{DNSName: "shared.tail1.ts.net.", HostName: "shared",
				TailscaleIPs: []string{"100.64.0.9"}, Online: true, ShareeNode: true},
		},
	}
	peers := st.peers()
	if len(peers) != 3 {
		t.Fatalf("peers = %d, want self + two own Macs (shared-in excluded): %+v", len(peers), peers)
	}
	if !peers[0].Self || peers[0].Name != "mac-pro" {
		t.Fatalf("first peer = %+v, want this Mac", peers[0])
	}
	// Online Macs come before offline ones.
	if peers[1].Name != "mac-mini" || !peers[1].Online {
		t.Fatalf("second peer = %+v, want the online mac-mini", peers[1])
	}
	if peers[2].Name != "asleep" || peers[2].Online {
		t.Fatalf("third peer = %+v, want the offline one kept", peers[2])
	}
	// IPv4 with the remote port, which is what the link dials.
	if peers[1].Address != "100.64.0.2:47823" {
		t.Fatalf("address = %q, want the IPv4 with the remote port", peers[1].Address)
	}
	// A name is matched to its tailnet address, which is how a host saved
	// over the LAN moves to the tailnet without pairing again.
	if got := tailscaleAddressFor(st, "mac-mini"); got != "100.64.0.2:47823" {
		t.Fatalf("tailscaleAddressFor = %q", got)
	}
	if got := tailscaleAddressFor(st, "unknown"); got != "" {
		t.Fatalf("tailscaleAddressFor(unknown) = %q, want empty", got)
	}
	// A tailnet that is not running offers nothing to add.
	stopped := tailscaleStatus{BackendState: "Stopped", Peer: st.Peer}
	if stopped.running() {
		t.Fatal("a stopped tailnet reported running")
	}
}

// A Homebrew wrapper left behind after the app was removed must read as
// "Tailscale is not installed", not as a broken tailnet.
func TestTailscaleStaleWrapperIsSkipped(t *testing.T) {
	dir := t.TempDir()
	gone := filepath.Join(dir, "Missing.app", "Contents", "MacOS", "Tailscale")
	wrapper := filepath.Join(dir, "tailscale")
	script := "#!/bin/sh\n" + gone + " \"$@\"\n"
	if err := os.WriteFile(wrapper, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if usableTailscaleBinary(wrapper) {
		t.Fatal("a wrapper pointing at a missing app counted as the CLI")
	}
	// With the target back, the same wrapper is usable.
	bin := filepath.Join(dir, "Missing.app", "Contents", "MacOS")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(gone, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if !usableTailscaleBinary(wrapper) {
		t.Fatal("a wrapper with its target present was skipped")
	}
}

// A host the user renamed still finds its Mac on the tailnet by the name it
// was paired under, and one paired over the LAN finds it by the tailnet name
// recorded at pairing.
func TestTailnetAddressForRenamedHost(t *testing.T) {
	st := tailscaleStatus{
		BackendState: "Running",
		Self:         tailscalePeer{DNSName: "pro.t.ts.net.", HostName: "pro", TailscaleIPs: []string{"100.64.0.1"}, Online: true},
		Peer: []tailscalePeer{{DNSName: "mac-mini.t.ts.net.", HostName: "mac-mini",
			TailscaleIPs: []string{"100.64.0.2"}, Online: true}},
	}
	w := &workspace{tailnet: st}

	// Renamed by the user, paired under its tailnet name: still found.
	renamed := remoteHost{Name: "Studio Mac", Tailnet: "mac-mini", Address: "192.168.1.20:47823"}
	if got := w.tailnetAddressFor(renamed); got != "100.64.0.2:47823" {
		t.Fatalf("renamed host resolved to %q, want its tailnet address", got)
	}
	// Paired over the LAN, no tailnet name recorded: falls back to the name.
	lan := remoteHost{Name: "mac-mini", Address: "192.168.1.20:47823"}
	if got := w.tailnetAddressFor(lan); got != "100.64.0.2:47823" {
		t.Fatalf("LAN host resolved to %q, want its tailnet address", got)
	}
	// A tailnet that is down resolves nothing, so the LAN stays in use.
	w.tailnet.BackendState = "Stopped"
	if got := w.tailnetAddressFor(lan); got != "" {
		t.Fatalf("stopped tailnet resolved %q, want empty", got)
	}
}
