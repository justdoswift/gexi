package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"tailscale.com/client/local"
	"tailscale.com/ipn"
	"tailscale.com/ipn/ipnstate"
	"tailscale.com/tsnet"
	"tailscale.com/types/key"
)

// The tailnet is the app's own Tailscale node, embedded with tsnet rather
// than borrowed from a Tailscale.app the user has to install and sign in to.
// gexi joins the tailnet as one device, serves the remote protocol on the
// tailnet address only, and hands the sign-in link to Settings when the
// node needs one. Nothing is added to the system: no app, no network
// extension, no config file of somebody else's.
//
// The node starts only when remote access is on. A user who never turns it
// on never creates a Tailscale account and never sees any of this.

const tailnetHostname = "gexi"

// tailnetNode is the running node, or nil while it is off. It is replaced
// wholesale when the user turns remote access on or off, so every field is
// valid under its own lock or immutable after newTailnetNode.
type tailnetNode struct {
	srv *tsnet.Server
	lc  *local.Client
	dir string
	// cancel ends the watcher and the Up call when the node closes.
	cancel  context.CancelFunc
	httpSrv *http.Server
	// onChange repaints the page when the node's state moves on its own,
	// such as when the user finishes signing in in a browser.
	onChange func()

	// serveMu guards httpSrv, which two goroutines may reach at once when
	// the node comes up while the page is redrawn.
	serveMu sync.Mutex

	// mu guards the state the UI reads while Up runs on its own goroutine.
	mu    sync.Mutex
	state string // ipn.State, "" until the first read
	url   string // the sign-in link, while the node needs one
	ip    string // this Mac's tailnet address, once running
	err   string // why the node could not come up
}

// tailnetStateDir is where the node keeps its key and profile: beside the
// app's own settings, so a dev build has its own node instead of joining
// the tailnet as the installed app.
func tailnetStateDir() string {
	return filepath.Join(supportDir(), "tailnet")
}

// newTailnetNode makes the server without contacting control: Start is what
// does that, and it runs on the goroutine that dials the tailnet.
func newTailnetNode(dir string) *tailnetNode {
	n := &tailnetNode{dir: dir}
	n.srv = &tsnet.Server{
		Dir:      dir,
		Hostname: tailnetHostname,
		// Only the messages a person can act on reach the log: the sign-in
		// link, and why a start failed. The backend's own log is chatty
		// enough to slow a release build down for no one's benefit.
		UserLogf: log.Printf,
	}
	return n
}

// start brings the node up without waiting for a person. Start connects to
// control and returns once the backend is initialized; a node that has been
// signed in before reaches Running on its own, and a fresh one stops at
// NeedsLogin with a sign-in link that Status reports. Up is not used here:
// it waits for Running, which a node nobody has signed in to never reaches,
// and the page would have no state to show while it waited.
//
// The node starts wanting to run, so Start is itself what asks control for
// the link. That is the intent: remote access is on, the one step left is a
// sign-in, and the page has to be able to show the link. It costs nothing
// on the user's tailnet until they open it, because an unauthorized node
// is not admitted.
func (n *tailnetNode) start() {
	if err := n.srv.Start(); err != nil {
		n.setErr(fmt.Errorf("starting the tailnet node: %w", err))
		return
	}
	lc, err := n.srv.LocalClient()
	if err != nil {
		n.setErr(fmt.Errorf("reading the tailnet node: %w", err))
		return
	}
	n.lc = lc
	ctx, cancel := context.WithCancel(context.Background())
	n.cancel = cancel
	// Read once after Start so the link is in hand before the page asks:
	// Start already had control make one, and the page's first draw should
	// show it rather than an empty row for the few seconds control takes.
	go func() {
		for i := 0; i < 6; i++ {
			time.Sleep(time.Second)
			n.refresh()
			if s := n.snapshot(); s.URL != "" || s.State == "Running" || s.Err != "" {
				if n.onChange != nil {
					n.onChange()
				}
				return
			}
		}
	}()
	go n.watch(ctx)
}

// watch follows the node's state until the context ends. Every change
// repaints through onChange, which the workspace sets before starting.
func (n *tailnetNode) watch(ctx context.Context) {
	lc := n.lc
	if lc == nil {
		return
	}
	watcher, err := lc.WatchIPNBus(ctx, ipn.NotifyInitialState)
	if err != nil {
		return
	}
	defer watcher.Close()
	for {
		msg, err := watcher.Next()
		if err != nil {
			return
		}
		if msg.State != nil && *msg.State == ipn.Running {
			n.forgetURL()
			n.refresh()
			if n.onChange != nil {
				n.onChange()
			}
			return
		}
		// The BusWatcher route is where control hands over the link it
		// made for StartLogin, so this is the write that keeps it.
		if msg.BrowseToURL != nil && *msg.BrowseToURL != "" {
			n.setURL(*msg.BrowseToURL)
			if n.onChange != nil {
				n.onChange()
			}
		}
	}
}

// refresh reads the current status into the fields the page shows.
func (n *tailnetNode) refresh() {
	lc := n.lc
	if lc == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	st, err := lc.Status(ctx)
	if err != nil {
		n.setErr(err)
		return
	}
	n.apply(st, "")
}

// apply copies a status into the node's fields. errText is a start error
// the status cannot express, kept for the page.
func (n *tailnetNode) apply(st *ipnstate.Status, errText string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if st != nil {
		n.state = st.BackendState
		if st.AuthURL != "" {
			n.url = st.AuthURL
			n.persistURL(st.AuthURL)
		}
		n.ip = ""
		for _, ip := range st.TailscaleIPs {
			if ip.Is4() {
				n.ip = ip.String()
				break
			}
		}
	}
	if errText != "" {
		n.err = errText
	}
}

func (n *tailnetNode) setErr(err error) {
	if err == nil {
		return
	}
	n.mu.Lock()
	n.err = err.Error()
	n.mu.Unlock()
}

func (n *tailnetNode) setURL(url string) {
	n.mu.Lock()
	n.url = url
	n.mu.Unlock()
	n.persistURL(url)
}

// peerName reports the tailnet name of the node an address belongs to, and
// whether that address is a tailnet peer at all. A request from the LAN
// answers false, which is what keeps the pairing code in play for it.
func (n *tailnetNode) peerName(remoteAddr string) (string, bool) {
	lc := n.lc
	if lc == nil {
		return "", false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	who, err := lc.WhoIs(ctx, remoteAddr)
	if err != nil || who == nil || who.Node == nil {
		return "", false
	}
	name := who.Node.ComputedName
	if name == "" {
		name = who.Node.Hostinfo.Hostname()
	}
	if name == "" {
		return "", false
	}
	return name, true
}

// status reads the node's current status, for the peer list.
func (n *tailnetNode) status() (*ipnstate.Status, error) {
	lc := n.lc
	if lc == nil {
		return nil, errors.New("the tailnet node is not started")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return lc.Status(ctx)
}

// hosts is the tailnet's devices as the add dialog lists them, or nil
// before the node is up.
func (n *tailnetNode) hosts() []tailscalePeerHost {
	st, err := n.status()
	if err != nil || st == nil {
		return nil
	}
	return tailnetPeersOf(st)
}

// peerView is the part of a status peer the list uses, taken out of
// ipnstate so the listing code does not carry a tailscale type.
type peerView struct {
	Name     string
	DNSName  string
	HostName string
	IPs      []net.IP
	Online   bool
}

// peerViews turns the status's peers into that plain form, keeping the
// user's own devices only: a shared-in node belongs to another tailnet.
func peerViews(peers map[key.NodePublic]*ipnstate.PeerStatus) []peerView {
	out := make([]peerView, 0, len(peers))
	for _, p := range peers {
		if p.ShareeNode {
			continue
		}
		out = append(out, peerView{
			DNSName:  p.DNSName,
			HostName: p.HostName,
			IPs:      addrsOf(p.TailscaleIPs),
			Online:   p.Online,
		})
	}
	return out
}

// addrsOf turns the status's addresses into net.IP values.
func addrsOf(addrs []netip.Addr) []net.IP {
	out := make([]net.IP, 0, len(addrs))
	for _, a := range addrs {
		out = append(out, net.IP(a.AsSlice()))
	}
	return out
}

// snapshot is what the page reads: state, link, address and error together,
// so a single draw cannot mix two states.
type tailnetSnapshot struct {
	State string
	URL   string
	IP    string
	Err   string
}

func (n *tailnetNode) snapshot() tailnetSnapshot {
	if n == nil {
		return tailnetSnapshot{}
	}
	n.mu.Lock()
	snap := tailnetSnapshot{State: n.state, URL: n.url, IP: n.ip, Err: n.err}
	n.mu.Unlock()
	if snap.URL == "" {
		snap.URL = n.storedURL()
	}
	return snap
}

// storedURL is the sign-in link kept from an earlier launch, so the page
// can still show the one step left without asking control again.
func (n *tailnetNode) storedURL() string {
	if n.dir == "" {
		return ""
	}
	data, err := os.ReadFile(filepath.Join(n.dir, "login-url"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

// persistURL keeps the link for the next launch. u.mu is held.
func (n *tailnetNode) persistURL(url string) {
	if n.dir == "" {
		return
	}
	_ = os.WriteFile(filepath.Join(n.dir, "login-url"), []byte(url), 0o600)
}

// forgetURL drops the stored link once the node is running.
func (n *tailnetNode) forgetURL() {
	if n.dir == "" {
		return
	}
	_ = os.Remove(filepath.Join(n.dir, "login-url"))
	n.mu.Lock()
	n.url = ""
	n.mu.Unlock()
}

// login asks control for a sign-in link. The link arrives on the watcher,
// not from this call.
func (n *tailnetNode) login() error {
	if n.lc == nil {
		return errors.New("the tailnet node is not started")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := n.lc.StartLoginInteractive(ctx); err != nil {
		return err
	}
	// The watcher shows the link when control sends it; read right after in
	// case it was already there.
	n.refresh()
	if n.onChange != nil {
		n.onChange()
	}
	return nil
}

// hostname is the name this Mac answers at on the tailnet, which is what the
// other Mac's add dialog lists.
func (n *tailnetNode) magicDNSName() string {
	lc := n.lc
	if lc == nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	st, err := lc.Status(ctx)
	if err != nil || st.Self == nil {
		return ""
	}
	return st.Self.DNSName
}

// dial reaches a tailnet peer through this node. The kernel has no route to
// the tailnet, so a peer is only reachable through the node's own stack.
func (n *tailnetNode) dial(ctx context.Context, network, addr string) (net.Conn, error) {
	if n.srv == nil {
		return nil, errors.New("the tailnet node is not started")
	}
	return n.srv.Dial(ctx, network, addr)
}

// listen serves HTTP on the tailnet address only: nothing on the tailnet
// reaches this port unless the node is up and the peer is on the same
// tailnet.
func (n *tailnetNode) listen() (net.Listener, error) {
	if n.srv == nil {
		return nil, errors.New("the tailnet node is not started")
	}
	return n.srv.Listen("tcp", ":"+strconv.Itoa(remotePort))
}

// stopServing closes the tailnet listener but keeps the node, which is what
// turns remote access off while this Mac still reaches other Macs.
func (n *tailnetNode) stopServing() {
	n.serveMu.Lock()
	defer n.serveMu.Unlock()
	if n.httpSrv != nil {
		_ = n.httpSrv.Close()
		n.httpSrv = nil
	}
}

// close stops the node and forgets its cancellation.
func (n *tailnetNode) close() {
	if n == nil {
		return
	}
	if n.httpSrv != nil {
		_ = n.httpSrv.Close()
		n.httpSrv = nil
	}
	if n.cancel != nil {
		n.cancel()
		n.cancel = nil
	}
	if n.srv != nil {
		_ = n.srv.Close()
	}
}

// serveHTTP serves the remote protocol on the tailnet listener until the
// node closes. The LAN listener is a separate serve call in remote.go.
func (n *tailnetNode) serveHTTP(h http.Handler) error {
	// A second call would replace the listener the first one is serving:
	// the node comes up once, and only its first serve counts.
	n.serveMu.Lock()
	if n.httpSrv != nil {
		n.serveMu.Unlock()
		return nil
	}
	defer n.serveMu.Unlock()
	ln, err := n.listen()
	if err != nil {
		return err
	}
	srv := &http.Server{Handler: h}
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			n.setErr(err)
		}
	}()
	n.httpSrv = srv
	return nil
}
