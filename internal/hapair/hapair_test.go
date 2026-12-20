package hapair

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Easy5GCore/EasyOpen5GS/internal/ha"
	"github.com/Easy5GCore/EasyOpen5GS/internal/hactl"
	"github.com/Easy5GCore/EasyOpen5GS/internal/hadb"
	"github.com/Easy5GCore/EasyOpen5GS/internal/hanet"
	"github.com/Easy5GCore/EasyOpen5GS/internal/hanode"
)

// Documentation addresses only (RFC 5737).
var (
	mgmtA, mgmtB         = netip.MustParseAddr("192.0.2.10"), netip.MustParseAddr("192.0.2.11")
	transitA, transitB   = netip.MustParseAddr("198.51.100.10"), netip.MustParseAddr("198.51.100.11")
	loopA, loopB         = netip.MustParseAddr("203.0.113.1"), netip.MustParseAddr("203.0.113.65")
	linkA, linkB         = netip.MustParseAddr("203.0.113.2"), netip.MustParseAddr("203.0.113.66")
	floatN2, floatN3     = "203.0.113.20/32", "203.0.113.21/32"
	floatDNS             = "203.0.113.22/32"
	n2File, dnsFile      = "05-easyopen5gs-dummy-n2.network", "05-easyopen5gs-dummy-dns.network"
	loopFile, transitNet = "05-easyopen5gs-dummy-bgp.network", "05-easyopen5gs-ens19.network"
)

// Test secrets: none of them may appear in any output.
const (
	testTokenSecret = "f3a9c2d4-test-token-secret-0000"
	testCAKey       = "-----BEGIN PRIVATE KEY-----\nTESTCAKEYMATERIAL\n-----END PRIVATE KEY-----\n"
	testCACert      = "-----BEGIN CERTIFICATE-----\nTESTCACERT\n-----END CERTIFICATE-----\n"
)

var testKEK = bytes.Repeat([]byte{0x5a}, 32)

func dummy(name string, addrs ...string) string {
	var b strings.Builder
	b.WriteString("# Managed by EasyOpen5GS. Edits here are overwritten: use the web UI.\n[Match]\nName=" + name + "\n\n[Network]\nConfigureWithoutCarrier=yes\n")
	for _, a := range addrs {
		b.WriteString("Address=" + a + "\n")
	}
	return b.String()
}

// host is a fake host under a temporary root.
type host struct {
	t    *testing.T
	root string
	mu   sync.Mutex
	now  time.Time
	// events is everything that happened, in order.
	events []string
	links  map[string][]netip.Addr
	local  []netip.Addr
	status ha.Status
	fresh  bool
	ctl    string // the controller's systemctl is-active answer
	kek    []byte
	// dropinsAtRewrite are the floating drop-ins that existed when the
	// persistent files lost their floating addresses (the API's deploy).
	dropinsAtRewrite map[string]string
	seedAfter        int // sleeps until the active node "seeds" (join)
	sleeps           int
}

func newHost(t *testing.T) *host {
	h := &host{t: t, root: t.TempDir(), now: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), links: map[string][]netip.Addr{}, ctl: "inactive", kek: testKEK}
	return h
}

func (h *host) path(p string) string { return filepath.Join(h.root, p) }

func (h *host) put(p, content string, mode os.FileMode) {
	h.t.Helper()
	if err := os.MkdirAll(filepath.Dir(h.path(p)), 0o755); err != nil {
		h.t.Fatal(err)
	}
	if err := os.WriteFile(h.path(p), []byte(content), mode); err != nil {
		h.t.Fatal(err)
	}
}

func (h *host) get(p string) string {
	b, err := os.ReadFile(h.path(p))
	if err != nil {
		return ""
	}
	return string(b)
}

func (h *host) event(format string, args ...any) {
	h.mu.Lock()
	h.events = append(h.events, fmt.Sprintf(format, args...))
	h.mu.Unlock()
}

// liveNodeA is a single node that serves a core: floating addresses in
// persistent dummy files.
func (h *host) liveNodeA() {
	h.put(filepath.Join(NetworkDir, n2File), dummy("dummy-n2", floatN2, floatN3), 0o644)
	h.put(filepath.Join(NetworkDir, dnsFile), dummy("dummy-dns", floatDNS), 0o644)
	h.put(filepath.Join(NetworkDir, loopFile), dummy("dummy-bgp", loopA.String()+"/32"), 0o644)
	h.put(filepath.Join(NetworkDir, transitNet), "[Match]\nName=ens19\n\n[Network]\nAddress="+transitA.String()+"/24\n", 0o644)
	h.put(CoreCACert, testCACert, 0o644)
	h.put(CoreCAKey, testCAKey, 0o600)
	h.local = []netip.Addr{mgmtA, transitA, loopA, netip.MustParseAddr("203.0.113.20"), netip.MustParseAddr("203.0.113.21"), netip.MustParseAddr("203.0.113.22")}
	h.links["dummy-n2"] = []netip.Addr{netip.MustParseAddr("203.0.113.20"), netip.MustParseAddr("203.0.113.21")}
	h.links["dummy-dns"] = []netip.Addr{netip.MustParseAddr("203.0.113.22")}
	h.links["ens19"] = []netip.Addr{transitA}
}

// Run is the host's commands.
func (h *host) Run(ctx context.Context, name string, args ...string) (string, error) {
	line := strings.TrimSpace(name + " " + strings.Join(args, " "))
	switch line {
	case "systemctl is-active " + ControllerUnit:
		return h.ctl + "\n", nil
	}
	h.event("cmd %s", line)
	switch line {
	case "networkctl reload":
		// networkd brings the pair link up with this node's address.
		if n, err := hanode.Load(h.path(hanode.Path)); err == nil {
			h.links[hanode.LinkInterface] = []netip.Addr{n.Link}
			if n.ID == hanode.B && strings.Contains(h.get(filepath.Join(NetworkDir, transitNet)), transitB.String()) {
				h.links["ens19"] = []netip.Addr{transitB}
			}
		}
	case "systemctl start " + ControllerUnit:
		h.ctl = "active"
		n, _ := hanode.Load(h.path(hanode.Path))
		role := ha.RoleStandby
		if h.get(hanode.ActiveMarker) != "" {
			role = ha.RoleActive
		}
		h.status, h.fresh = ha.Status{Node: string(n.ID), Role: role, Term: 1, Updated: h.now}, true
	case "systemctl restart " + APIUnit:
		h.api()
	}
	return "", nil
}

// api is the API's start on node a: it takes the redeploy request and
// deploys (the persistent dummies lose their floating addresses, the
// services move into the active target).
func (h *host) api() {
	req, ok, err := hactl.ReadRedeployRequest(h.path(hactl.RedeployRequestFile))
	if err != nil || !ok {
		return
	}
	h.dropinsAtRewrite = map[string]string{}
	for _, f := range []string{n2File, dnsFile} {
		h.dropinsAtRewrite[f] = h.get(hanet.DropinPath(hanode.NetworkDropinDir, f))
	}
	h.event("persistent files rewritten without floating addresses")
	h.put(filepath.Join(NetworkDir, n2File), dummy("dummy-n2"), 0o644)
	h.put(filepath.Join(NetworkDir, dnsFile), dummy("dummy-dns"), 0o644)
	h.put(filepath.Join(hanode.ActiveTargetWants, "open5gs-amfd.service"), "", 0o644)
	_ = hactl.WriteRedeployStatus(h.path(hactl.RedeployStatusFile), hactl.RedeployStatus{ID: req.ID, State: hactl.RedeployDone, JobID: 7, Detail: "deployed (job 7)"})
	_ = os.Remove(h.path(hactl.RedeployRequestFile))
}

func (h *host) Read(ctx context.Context) ([]byte, error) { return slices.Clone(h.kek), nil }
func (h *host) Write(ctx context.Context, k []byte) error {
	h.event("kek sealed")
	h.kek = slices.Clone(k)
	return nil
}

// data is the database side.
type data struct{ h *host }

func (d data) EnsureSecrets(ctx context.Context) error {
	d.h.event("data EnsureSecrets")
	for _, n := range []string{hadb.SecretRepl, hadb.SecretAdmin} {
		if d.h.get(hadb.SecretPath(n)) == "" {
			d.h.put(hadb.SecretPath(n), "pw-"+n+"-0123456789\n", 0o600)
		}
	}
	return nil
}
func (d data) Install(ctx context.Context) (bool, error) { d.h.event("data Install"); return true, nil }
func (d data) ProvisionUsers(ctx context.Context) error  { d.h.event("data ProvisionUsers"); return nil }
func (d data) Promote(ctx context.Context, forced bool) error {
	d.h.event("data Promote forced=%t", forced)
	return nil
}

func (h *host) env(out *bytes.Buffer, dry bool) *Env {
	gid := os.Getgid()
	return &Env{
		Root: h.root, Out: out, DryRun: dry, Run: h,
		Now: func() time.Time { h.mu.Lock(); defer h.mu.Unlock(); return h.now },
		Sleep: func(ctx context.Context, d time.Duration) {
			h.mu.Lock()
			h.now = h.now.Add(d)
			h.sleeps++
			seed := h.seedAfter > 0 && h.sleeps >= h.seedAfter
			h.mu.Unlock()
			if seed {
				// The active node seeded this node: the controller
				// clears the flag.
				h.put(ha.StateFile, `{"term":0,"last_active":false,"maintenance":false,"maintenance_version":0}`+"\n", 0o600)
			}
		},
		Data:       func(hanode.Node) DataSetup { return data{h} },
		KEK:        h,
		LocalAddrs: func() ([]netip.Addr, error) { return h.local, nil },
		LinkAddrs: func(iface string) ([]netip.Addr, error) {
			if a, ok := h.links[iface]; ok {
				return a, nil
			}
			if iface == "ens19" {
				return nil, nil
			}
			return nil, fmt.Errorf("no link %s", iface)
		},
		Status:  func() (ha.Status, bool, error) { return h.status, h.fresh, nil },
		GroupID: func(string) (int, error) { return gid, nil },
		Chown:   func(string, int, int) error { return nil },
	}
}

func wgPair(t *testing.T) (priv, pub string) {
	t.Helper()
	priv, err := NewWireGuardKey()
	if err != nil {
		t.Fatal(err)
	}
	pub, err = WireGuardPublic(priv)
	if err != nil {
		t.Fatal(err)
	}
	return priv, pub
}

func idA() Identity {
	return Identity{ID: hanode.A, Hostname: "core-a", Management: mgmtA, Transit: transitA, Loopback: loopA, Link: linkA, VMID: 201}
}

func idB(key string) Identity {
	return Identity{ID: hanode.B, Hostname: "core-b", Management: mgmtB, Transit: transitB, Loopback: loopB, Link: linkB, VMID: 202, WireGuardKey: key}
}

func fence() ha.FenceConfig {
	return ha.FenceConfig{APIURL: "https://192.0.2.200:8006", Node: "pve1", TokenID: "easyopen5gs@pve!fence", Secret: testTokenSecret,
		Fingerprint: strings.Repeat("ab", 32)}
}

func adoptInput(bPub string) AdoptInput {
	return AdoptInput{Own: idA(), Peer: idB(bPub), Fence: fence()}
}

// tree lists every file under root with its content and mode.
func tree(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		fi, _ := d.Info()
		rel, _ := filepath.Rel(root, p)
		if d.IsDir() {
			out[rel+"/"] = fi.Mode().String()
			return nil
		}
		b, _ := os.ReadFile(p)
		out[rel] = fi.Mode().String() + "\n" + string(b)
		return nil
	})
	return out
}

func indexOf(t *testing.T, events []string, prefix string) int {
	t.Helper()
	for i, e := range events {
		if strings.HasPrefix(e, prefix) {
			return i
		}
	}
	t.Fatalf("no event %q in %q", prefix, events)
	return -1
}

func noSecrets(t *testing.T, out string, extra ...string) {
	t.Helper()
	for _, s := range append([]string{testTokenSecret, "TESTCAKEYMATERIAL", "pw-ha_repl", "pw-ha_admin", fmt.Sprintf("%x", testKEK)}, extra...) {
		if s != "" && strings.Contains(out, s) {
			t.Errorf("the output shows a secret (%q):\n%s", s, out)
		}
	}
}

func TestAdoptStepOrder(t *testing.T) {
	h := newHost(t)
	h.liveNodeA()
	_, bPub := wgPair(t)
	var out bytes.Buffer
	if err := h.env(&out, false).Adopt(context.Background(), adoptInput(bPub)); err != nil {
		t.Fatalf("adopt: %v\n%s", err, out.String())
	}
	// The floating addresses were under /run, exactly as the persistent
	// files had them, when the deployment took them out of the files.
	want := map[string]string{n2File: hanet.DropinContent([]string{floatN2, floatN3}), dnsFile: hanet.DropinContent([]string{floatDNS})}
	for f, w := range want {
		if got := h.dropinsAtRewrite[f]; got != w {
			t.Errorf("drop-in of %s when the persistent file was rewritten:\n%q\nwant\n%q", f, got, w)
		}
	}
	if h.get(hanode.ActiveMarker) == "" {
		t.Error("no active marker")
	}
	ev := h.events
	order := []string{"data EnsureSecrets", "data Install", "data ProvisionUsers", "data Promote forced=true",
		"cmd systemctl start " + ControllerUnit, "cmd systemctl restart " + APIUnit, "persistent files rewritten"}
	last := -1
	for _, e := range order {
		i := indexOf(t, ev, e)
		if i < last {
			t.Errorf("%q happened before the step it follows: %q", e, ev)
		}
		last = i
	}
	// The pair link came up before the databases restarted.
	if indexOf(t, ev, "cmd networkctl reload") > indexOf(t, ev, "data Install") {
		t.Errorf("networkd reloaded after the databases: %q", ev)
	}
	st, err := ha.ReadState(h.path(ha.StateFile))
	if err != nil || st.Term != 1 || !st.LastActive {
		t.Errorf("state %+v %v: want term 1, last active", st, err)
	}
	for _, p := range []string{ha.PairKeyFile, ha.FenceFile} {
		fi, err := os.Stat(h.path(p))
		if err != nil || fi.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v %v, want 0600", p, fi, err)
		}
	}
	if fi, err := os.Stat(h.path(hanode.WireGuardKeyFile)); err != nil || fi.Mode().Perm() != 0o640 {
		t.Errorf("WireGuard key: %v %v, want 0640", fi, err)
	}
	n, err := hanode.Load(h.path(hanode.Path))
	if err != nil || n.ID != hanode.A || n.Peer.WireGuardKey != bPub || n.Peer.VMID != 202 {
		t.Errorf("node.yaml: %+v %v", n, err)
	}
	if !strings.Contains(h.get(ha.FenceFile), "peer_vmid: 202") {
		t.Errorf("fence.yaml does not fence node b:\n%s", h.get(ha.FenceFile))
	}
	for i, name := range AdoptSteps {
		if !strings.Contains(out.String(), fmt.Sprintf("Step %d/%d: %s", i+1, len(AdoptSteps), name)) {
			t.Errorf("step %d (%s) not printed", i+1, name)
		}
	}
	noSecrets(t, out.String(), strings.TrimSpace(h.get(ha.PairKeyFile)), strings.TrimSpace(h.get(hanode.WireGuardKeyFile)))
}

func TestAdoptIsIdempotent(t *testing.T) {
	h := newHost(t)
	h.liveNodeA()
	_, bPub := wgPair(t)
	var out bytes.Buffer
	if err := h.env(&out, false).Adopt(context.Background(), adoptInput(bPub)); err != nil {
		t.Fatalf("adopt: %v\n%s", err, out.String())
	}
	before := tree(t, h.root)
	h.events = nil
	out.Reset()
	if err := h.env(&out, false).Adopt(context.Background(), adoptInput(bPub)); err != nil {
		t.Fatalf("second adopt: %v\n%s", err, out.String())
	}
	if strings.Contains(out.String(), "  - wrote ") {
		t.Errorf("the second run wrote files:\n%s", out.String())
	}
	for _, e := range h.events {
		if strings.Contains(e, "restart "+APIUnit) {
			t.Errorf("the second run redeployed: %q", h.events)
		}
	}
	after := tree(t, h.root)
	for p, c := range before {
		if after[p] != c && p != ha.StateFile[1:] {
			t.Errorf("%s changed on the second run", p)
		}
	}
	if !strings.Contains(out.String(), "already deployed for the pair") {
		t.Errorf("the second run does not say the node is converted:\n%s", out.String())
	}
}

func TestAdoptDryRunChangesNothing(t *testing.T) {
	h := newHost(t)
	h.liveNodeA()
	_, bPub := wgPair(t)
	before := tree(t, h.root)
	var out bytes.Buffer
	if err := h.env(&out, true).Adopt(context.Background(), adoptInput(bPub)); err != nil {
		t.Fatalf("dry run: %v\n%s", err, out.String())
	}
	if after := tree(t, h.root); !mapsEqual(before, after) {
		t.Errorf("the dry run changed files")
	}
	if len(h.events) != 0 {
		t.Errorf("the dry run ran commands: %q", h.events)
	}
	s := out.String()
	for _, want := range []string{
		"(dry run: nothing is changed)",
		"would write " + hanet.DropinPath(hanode.NetworkDropinDir, n2File) + " (0644 root)",
		"would write " + hanode.ActiveMarker,
		"would write " + hanode.Path + " (0644 root)",
		"would write " + ha.PairKeyFile + " (0600 root)",
		"would write " + ha.FenceFile + " (0600 root)",
		"would write " + hanode.WireGuardKeyFile + " (0640 root:" + WireGuardGroup + ")",
		"would run: networkctl reload",
		"would make the databases primary (forced)",
		"would run: systemctl enable " + ControllerUnit,
		"would write " + hactl.RedeployRequestFile + " and restart " + APIUnit,
	} {
		if !strings.Contains(s, want) {
			t.Errorf("dry run output lacks %q:\n%s", want, s)
		}
	}
	for i, name := range AdoptSteps {
		if !strings.Contains(s, fmt.Sprintf("Step %d/%d: %s", i+1, len(AdoptSteps), name)) {
			t.Errorf("step %d (%s) not printed", i+1, name)
		}
	}
	// The drop-ins are written before anything that rewrites the
	// persistent files is asked for.
	if strings.Index(s, "would write "+hanet.DropinPath(hanode.NetworkDropinDir, n2File)) > strings.Index(s, "would write "+hactl.RedeployRequestFile) {
		t.Error("dry run: the redeploy comes before the drop-ins")
	}
	noSecrets(t, s)
}

func mapsEqual(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

func TestAdoptRefusesTheWrongHost(t *testing.T) {
	h := newHost(t)
	h.liveNodeA()
	h.local = []netip.Addr{mgmtB}
	_, bPub := wgPair(t)
	var out bytes.Buffer
	err := h.env(&out, false).Adopt(context.Background(), adoptInput(bPub))
	if err == nil || !strings.Contains(err.Error(), "not on this host") {
		t.Fatalf("err %v, want a refusal", err)
	}
	if h.get(hanode.Path) != "" {
		t.Error("node.yaml written on the wrong host")
	}
}

func TestAdoptRefusesWhileANetworkChangeWaits(t *testing.T) {
	h := newHost(t)
	h.liveNodeA()
	h.put(NetPending, "tx-1\n", 0o644)
	_, bPub := wgPair(t)
	var out bytes.Buffer
	if err := h.env(&out, false).Adopt(context.Background(), adoptInput(bPub)); err == nil || !strings.Contains(err.Error(), "waits for confirmation") {
		t.Fatalf("err %v, want a refusal", err)
	}
}

func TestAdoptNeverReactivatesAStandby(t *testing.T) {
	h := newHost(t)
	h.liveNodeA()
	_, bPub := wgPair(t)
	var out bytes.Buffer
	if err := h.env(&out, false).Adopt(context.Background(), adoptInput(bPub)); err != nil {
		t.Fatal(err)
	}
	h.status.Role = ha.RoleStandby
	if err := h.env(&out, false).Adopt(context.Background(), adoptInput(bPub)); err == nil || !strings.Contains(err.Error(), "standby") {
		t.Fatalf("err %v, want a refusal on a standby", err)
	}
}

// adopted is node a after adopt, for the bundle.
func adopted(t *testing.T) (*host, string) {
	h := newHost(t)
	h.liveNodeA()
	_, bPub := wgPair(t)
	var out bytes.Buffer
	if err := h.env(&out, false).Adopt(context.Background(), adoptInput(bPub)); err != nil {
		t.Fatalf("adopt: %v\n%s", err, out.String())
	}
	return h, bPub
}

func TestBundleRoundTrip(t *testing.T) {
	h, bPub := adopted(t)
	path := filepath.Join(t.TempDir(), "bundle.yaml")
	var out bytes.Buffer
	if err := h.env(&out, false).MakeBundle(context.Background(), path); err != nil {
		t.Fatalf("bundle: %v\n%s", err, out.String())
	}
	fi, err := os.Stat(path)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("bundle file %v %v: want 0600", fi, err)
	}
	b, err := LoadBundle(path)
	if err != nil {
		t.Fatal(err)
	}
	aPub, _ := WireGuardPublic(strings.TrimSpace(h.get(hanode.WireGuardKeyFile)))
	switch {
	case b.A.Management != mgmtA || b.B.Management != mgmtB || b.A.VMID != 201 || b.B.VMID != 202:
		t.Errorf("identities %+v %+v", b.A, b.B)
	case b.A.WireGuardKey != aPub || b.B.WireGuardKey != bPub:
		t.Error("WireGuard keys not carried")
	case b.PairKey != strings.TrimSpace(h.get(ha.PairKeyFile)):
		t.Error("pair key not carried")
	case b.ReplPassword != "pw-ha_repl-0123456789" && b.ReplPassword != strings.TrimSpace(h.get(hadb.SecretPath(hadb.SecretRepl))):
		t.Error("replication password not carried")
	case b.KEK != fmt.Sprintf("%x", testKEK):
		t.Error("KEK not carried")
	case b.CoreCAKey != testCAKey || b.CoreCACert != testCACert:
		t.Error("core CA not carried")
	case b.Fence.PeerVMID != 201 || b.Fence.Secret != testTokenSecret:
		t.Errorf("node b's fence: peer_vmid %d", b.Fence.PeerVMID)
	case b.TransitInterface != "ens19" || b.TransitPrefixLen != 24:
		t.Errorf("transit %s/%d", b.TransitInterface, b.TransitPrefixLen)
	}
	noSecrets(t, out.String(), b.PairKey, b.ReplPassword, b.AdminPassword)

	// A bundle others can read is refused.
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadBundle(path); err == nil {
		t.Error("a 0644 bundle was accepted")
	}
}

func TestBundleOnlyOnNodeA(t *testing.T) {
	h, _ := adopted(t)
	n, _ := hanode.Load(h.path(hanode.Path))
	n.ID, n.Peer.ID = hanode.B, hanode.A
	b, _ := marshalNode(n)
	h.put(hanode.Path, string(b), 0o644)
	var out bytes.Buffer
	if err := h.env(&out, false).MakeBundle(context.Background(), filepath.Join(t.TempDir(), "b.yaml")); err == nil {
		t.Fatal("a bundle was made on node b")
	}
}

// nodeB is a freshly installed node b with its WireGuard key.
func nodeB(t *testing.T) (*host, Bundle) {
	t.Helper()
	a, _ := adopted(t)
	h := newHost(t)
	h.local = []netip.Addr{mgmtB}
	h.links["ens19"] = nil
	h.kek = bytes.Repeat([]byte{0x11}, 32) // its own installation's
	var out bytes.Buffer
	pub, err := h.env(&out, false).Keygen(context.Background())
	if err != nil || pub == "" {
		t.Fatalf("keygen: %q %v", pub, err)
	}
	// Node a knows node b's key (adopt --peer-wireguard-key).
	n, _ := hanode.Load(a.path(hanode.Path))
	n.Peer.WireGuardKey = pub
	nb, _ := marshalNode(n)
	a.put(hanode.Path, string(nb), 0o644)
	path := filepath.Join(t.TempDir(), "bundle.yaml")
	if err := a.env(&out, false).MakeBundle(context.Background(), path); err != nil {
		t.Fatalf("bundle: %v\n%s", err, out.String())
	}
	b, err := LoadBundle(path)
	if err != nil {
		t.Fatal(err)
	}
	return h, b
}

func TestJoin(t *testing.T) {
	h, b := nodeB(t)
	h.seedAfter = 3
	var out bytes.Buffer
	if err := h.env(&out, false).Join(context.Background(), JoinInput{Bundle: b}); err != nil {
		t.Fatalf("join: %v\n%s", err, out.String())
	}
	n, err := hanode.Load(h.path(hanode.Path))
	if err != nil || n.ID != hanode.B || n.Peer.Management != mgmtA {
		t.Fatalf("node.yaml %+v %v", n, err)
	}
	if !strings.Contains(h.get(filepath.Join(NetworkDir, transitNet)), "Address="+transitB.String()+"/24") {
		t.Errorf("transit file:\n%s", h.get(filepath.Join(NetworkDir, transitNet)))
	}
	if h.get(filepath.Join(NetworkDir, "05-easyopen5gs-ha0.netdev")) == "" {
		t.Error("no pair link")
	}
	if normalizeKEK(h.kek) != fmt.Sprintf("%x", testKEK) {
		t.Error("the pair's KEK was not sealed")
	}
	if h.get(CoreCAKey) != testCAKey {
		t.Error("core CA key not written")
	}
	if !strings.Contains(h.get(ha.FenceFile), "peer_vmid: 201") {
		t.Errorf("node b's fence:\n%s", h.get(ha.FenceFile))
	}
	ev := h.events
	order := []string{"cmd networkctl reload", "data Install", "data ProvisionUsers", "cmd systemctl start " + ControllerUnit,
		"cmd systemctl restart " + APIUnit, "cmd systemctl start " + RenderUnit, "cmd systemctl enable --now " + RenderTimer}
	last := -1
	for _, e := range order {
		i := indexOf(t, ev, e)
		if i < last {
			t.Errorf("%q out of order: %q", e, ev)
		}
		last = i
	}
	for _, e := range ev {
		if strings.Contains(e, "Promote") || strings.Contains(e, "EnsureSecrets") {
			t.Errorf("join made node b primary or new secrets: %q", ev)
		}
	}
	if h.get(hanode.ActiveMarker) != "" {
		t.Error("join marked node b active")
	}
	noSecrets(t, out.String(), b.PairKey, b.ReplPassword, b.AdminPassword, b.KEK)

	// Again: nothing written, the seed is not asked for again.
	out.Reset()
	h.events = nil
	if err := h.env(&out, false).Join(context.Background(), JoinInput{Bundle: b}); err != nil {
		t.Fatalf("second join: %v\n%s", err, out.String())
	}
	if strings.Contains(out.String(), "  - wrote ") {
		t.Errorf("the second join wrote files:\n%s", out.String())
	}
}

func TestJoinDryRun(t *testing.T) {
	h, b := nodeB(t)
	before := tree(t, h.root)
	h.events = nil
	var out bytes.Buffer
	if err := h.env(&out, true).Join(context.Background(), JoinInput{Bundle: b}); err != nil {
		t.Fatalf("dry run: %v\n%s", err, out.String())
	}
	if !mapsEqual(before, tree(t, h.root)) {
		t.Error("the dry run changed files")
	}
	if len(h.events) != 0 {
		t.Errorf("the dry run ran commands: %q", h.events)
	}
	s := out.String()
	for i, name := range JoinSteps {
		if !strings.Contains(s, fmt.Sprintf("Step %d/%d: %s", i+1, len(JoinSteps), name)) {
			t.Errorf("step %d (%s) not printed", i+1, name)
		}
	}
	for _, want := range []string{"would write " + hanode.Path, "would seal the pair's key-encryption key", "would run: systemctl start " + RenderUnit} {
		if !strings.Contains(s, want) {
			t.Errorf("dry run output lacks %q:\n%s", want, s)
		}
	}
	noSecrets(t, s, b.PairKey, b.ReplPassword, b.AdminPassword, b.KEK)
}

func TestJoinRefusesAnotherKey(t *testing.T) {
	h, b := nodeB(t)
	_, other := wgPair(t)
	b.B.WireGuardKey = other
	var out bytes.Buffer
	if err := h.env(&out, false).Join(context.Background(), JoinInput{Bundle: b}); err == nil || !strings.Contains(err.Error(), "WireGuard key") {
		t.Fatalf("err %v, want a key mismatch", err)
	}
	if h.get(hanode.Path) != "" {
		t.Error("node.yaml written with a foreign bundle")
	}
}

func TestInit(t *testing.T) {
	h := newHost(t)
	h.local = []netip.Addr{mgmtB}
	_, aPub := wgPair(t)
	a := idA()
	a.WireGuardKey = aPub
	in := InitInput{Own: idB(""), Peer: a}
	var out bytes.Buffer
	pub, err := h.env(&out, false).Init(context.Background(), in)
	if err != nil || pub == "" {
		t.Fatalf("init: %q %v\n%s", pub, err, out.String())
	}
	if !strings.Contains(out.String(), "This node's WireGuard public key: "+pub) {
		t.Error("public key not printed")
	}
	before := tree(t, h.root)
	out.Reset()
	pub2, err := h.env(&out, false).Init(context.Background(), in)
	if err != nil || pub2 != pub {
		t.Fatalf("second init: %q %v", pub2, err)
	}
	if !mapsEqual(before, tree(t, h.root)) {
		t.Error("the second init changed files")
	}
	// Another identity is refused without --replace.
	other := in
	other.Own.Link = netip.MustParseAddr("203.0.113.67")
	if _, err := h.env(&out, false).Init(context.Background(), other); err == nil {
		t.Error("init replaced another identity")
	}
	other.Replace = true
	if _, err := h.env(&out, false).Init(context.Background(), other); err != nil {
		t.Errorf("init --replace: %v", err)
	}
	noSecrets(t, out.String(), strings.TrimSpace(h.get(hanode.WireGuardKeyFile)))
}

func TestInitRefusesALiveCore(t *testing.T) {
	h := newHost(t)
	h.liveNodeA()
	_, bPub := wgPair(t)
	var out bytes.Buffer
	_, err := h.env(&out, false).Init(context.Background(), InitInput{Own: idA(), Peer: idB(bPub)})
	if err == nil || !strings.Contains(err.Error(), "ha adopt") {
		t.Fatalf("err %v, want a pointer to adopt", err)
	}
	if h.get(hanode.Path) != "" {
		t.Error("node.yaml written on a live core")
	}
}

func TestKeygenKeepsTheKey(t *testing.T) {
	h := newHost(t)
	var out bytes.Buffer
	p1, err := h.env(&out, false).Keygen(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	p2, err := h.env(&out, false).Keygen(context.Background())
	if err != nil || p1 != p2 {
		t.Fatalf("second keygen %q %v, want %q", p2, err, p1)
	}
	priv := strings.TrimSpace(h.get(hanode.WireGuardKeyFile))
	if strings.Contains(out.String(), priv) {
		t.Error("the private key was printed")
	}
	// Dry run on a host without a key writes nothing.
	h2 := newHost(t)
	out.Reset()
	if _, err := h2.env(&out, true).Keygen(context.Background()); err != nil {
		t.Fatal(err)
	}
	if h2.get(hanode.WireGuardKeyFile) != "" || !strings.Contains(out.String(), "would write "+hanode.WireGuardKeyFile) {
		t.Errorf("dry keygen:\n%s", out.String())
	}
}

func TestWireGuardPublicMatchesWg(t *testing.T) {
	// RFC 7748 6.1 test vector (Alice), as `wg pubkey` computes it.
	priv := "dwdtCnMYpX08FsFyUbJmRd9ML4frwJkqsXf7pR25LCo="
	want := "hSDwCYkwp1R0i33ctD73Wg2/Og0mOBr066SpjqqbTmo="
	if got, err := WireGuardPublic(priv); err != nil || got != want {
		t.Fatalf("WireGuardPublic = %q, %v; want %q", got, err, want)
	}
}

func TestPrintStatus(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 10, 0, time.UTC)
	st := ha.Status{Node: "a", Role: ha.RoleActive, Term: 3, Updated: now.Add(-time.Second), Health: ha.Health{OK: true}}
	st.Peer.Node, st.Peer.Role, st.Peer.Unseeded = "b", ha.RoleFault, true
	var out bytes.Buffer
	PrintStatus(&out, st, false, now)
	for _, want := range []string{"Node a: ACTIVE, term 3", "Peer b", "not seeded yet", "health:      OK"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("status lacks %q:\n%s", want, out.String())
		}
	}
}

// fakeHypervisor answers the peer VM's state (never stops anything here).
type fakeHypervisor struct {
	state, lock string
	err         error
	peer        int
	stopped     bool
}

func (f *fakeHypervisor) PeerState(context.Context) (string, string, error) {
	return f.state, f.lock, f.err
}
func (f *fakeHypervisor) StopPeer(context.Context, time.Duration) error {
	f.stopped = true
	return nil
}

// The fencing settings are tried (a read of the peer VM's state, also in a
// dry run) before anything changes: a wrong token, ACL or certificate
// fingerprint stops the adoption and the join at their first step.
func TestFencingCheckedFirst(t *testing.T) {
	h := newHost(t)
	h.liveNodeA()
	_, bPub := wgPair(t)
	hv := &fakeHypervisor{err: errors.New("pve: the server certificate is not the pinned one")}
	var out bytes.Buffer
	env := h.env(&out, true)
	env.Hypervisor = func(fc ha.FenceConfig) (ha.Fencer, error) { hv.peer = fc.PeerVMID; return hv, nil }
	before := tree(t, h.root)
	err := env.Adopt(context.Background(), adoptInput(bPub))
	if err == nil || !strings.Contains(err.Error(), "fencing does not work") || !strings.Contains(err.Error(), "pinned") {
		t.Fatalf("err %v, want the fencing refusal", err)
	}
	if hv.peer != 202 || hv.stopped {
		t.Fatalf("asked about VM %d, stopped %t", hv.peer, hv.stopped)
	}
	if after := tree(t, h.root); !mapsEqual(before, after) {
		t.Error("files changed after a failed fencing check")
	}
	// Working settings: noted, and the dry run goes on.
	hv.err, hv.state = nil, "running"
	out.Reset()
	if err := env.Adopt(context.Background(), adoptInput(bPub)); err != nil {
		t.Fatalf("dry run: %v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "fencing works: the hypervisor reports the peer's VM 202 running") {
		t.Fatalf("output:\n%s", out.String())
	}
	noSecrets(t, out.String())
}
