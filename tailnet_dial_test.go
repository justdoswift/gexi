package main

import (
	"context"
	"net"
	"testing"
	"time"
)

// TestIsTailnetAddr: a tailnet address is the CGNAT block Tailscale hands out
// or its IPv6 prefix, and nothing else. A LAN address must not be routed
// through the node: the node cannot reach it.
func TestIsTailnetAddr(t *testing.T) {
	for _, c := range []struct {
		addr string
		want bool
	}{
		{"100.64.0.1:47823", true},
		{"100.127.255.254:47823", true},
		{"100.63.0.1:47823", false},  // just below the block
		{"100.128.0.1:47823", false}, // just above it
		{"192.168.1.20:47823", false},
		{"[fd7a:115c:a1e0::1]:47823", true},
		{"[fd7a:115c:a1e1::1]:47823", false},
		{"studio-mac:47823", false}, // a name, resolved by the system
	} {
		if got := isTailnetAddr(c.addr); got != c.want {
			t.Errorf("isTailnetAddr(%q) = %v, want %v", c.addr, got, c.want)
		}
	}
}

// TestDialRemoteUsesTheNodeForTailnet: a tailnet address is dialled through
// the app's node, because the kernel has no route to it; everything else
// goes to the system dialer.
func TestDialRemoteUsesTheNodeForTailnet(t *testing.T) {
	// A node with no tsnet server fails the dial, which is how we tell the
	// call reached it instead of the system.
	setTailnetDialer(&tailnetNode{})
	defer setTailnetDialer(nil)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := dialRemote(ctx, "tcp", "100.64.0.2:47823"); err == nil {
		t.Fatal("a tailnet address was dialled without the node's error")
	}

	// A LAN address goes to the system, which refuses it here, but not with
	// the node's "not started" message.
	_, err := dialRemote(ctx, "tcp", "127.0.0.1:1")
	if err != nil {
		if _, isNet := err.(*net.OpError); !isNet {
			t.Fatalf("LAN dial returned %v, want a network error", err)
		}
	}
}
