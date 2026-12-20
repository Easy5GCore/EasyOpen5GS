package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"net/netip"
	"os"
	"strings"
	"time"

	"github.com/Easy5GCore/EasyOpen5GS/internal/appconfig"
	"github.com/Easy5GCore/EasyOpen5GS/internal/ha"
	"github.com/Easy5GCore/EasyOpen5GS/internal/hactl"
	"github.com/Easy5GCore/EasyOpen5GS/internal/hadb"
	"github.com/Easy5GCore/EasyOpen5GS/internal/hanode"
	"github.com/Easy5GCore/EasyOpen5GS/internal/hapair"
	"github.com/Easy5GCore/EasyOpen5GS/internal/logging"
)

const haUsage = `easyopen5gs-agent ha: high availability (run as root)

  easyopen5gs-agent ha                 run the HA controller (easyopen5gs-ha.service)
  easyopen5gs-agent ha keygen          make this node's WireGuard key; print the public key
  easyopen5gs-agent ha init  ...       write this node's identity (node.yaml) and WireGuard key
                                       (flags, or --bundle F on node b)
  easyopen5gs-agent ha adopt ...       convert this live single node into node a of a pair
  easyopen5gs-agent ha bundle --out F  (node a) write the pair bundle for node b (0600)
  easyopen5gs-agent ha join --bundle F (node b, freshly installed) join the pair as the standby
  easyopen5gs-agent ha render          (standby) render this node's files from the replicated data
  easyopen5gs-agent ha status          show the controller's status

Every command but status takes --dry-run: it changes nothing and prints every step.
Order: ha keygen on node b; ha adopt on node a (with node b's public key);
ha bundle on node a; copy the bundle to node b (scp); ha join on node b.
`

// haPairCommand runs a pairing subcommand.
func haPairCommand(ctx context.Context, sub string, args []string) error {
	switch sub {
	case "status":
		return haStatus(ctx)
	case "help", "-h", "--help":
		fmt.Print(haUsage)
		return nil
	}
	fs := flag.NewFlagSet("ha "+sub, flag.ContinueOnError)
	dry := fs.Bool("dry-run", false, "change nothing; print every step")
	cfgPath := fs.String("config", "", "configuration file")
	var id idFlags
	var fence fenceFlags
	var out, bundlePath string
	var yes, replace bool
	switch sub {
	case "keygen", "render":
	case "init", "adopt":
		id.register(fs, sub == "adopt")
		if sub == "init" {
			fs.BoolVar(&replace, "replace", false, "replace an existing, different node identity")
			fs.StringVar(&bundlePath, "bundle", "", "take node b's identity from the pair bundle instead of the flags")
		}
		if sub == "adopt" {
			fence.register(fs)
			fs.BoolVar(&yes, "yes", false, "adopt: convert without asking (the node keeps serving)")
		}
	case "bundle":
		fs.StringVar(&out, "out", "", "the bundle file to write (0600), e.g. /root/easyopen5gs-ha-bundle.yaml")
	case "join":
		fs.StringVar(&bundlePath, "bundle", "", "the pair bundle made on node a (ha bundle)")
		fs.BoolVar(&replace, "replace", false, "replace an existing, different node identity")
	default:
		fmt.Fprint(os.Stderr, haUsage)
		return fmt.Errorf("unknown command ha %s", sub)
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("ha %s: unexpected argument %q", sub, fs.Arg(0))
	}
	if os.Geteuid() != 0 && !*dry {
		return errors.New("run as root (sudo)")
	}
	cfg, err := appconfig.Load(*cfgPath)
	if err != nil {
		cfg = appconfig.Defaults()
	}
	log := logging.New(logging.Options{Level: logging.ParseLevel(cfg.Log.Level), JSON: cfg.Log.JSON})
	env := hapair.NewEnv(os.Stdout, *dry, func(n hanode.Node) hapair.DataSetup { return hadb.New(n, hadb.Deps{Log: log}) }, kekStore(cfg))

	switch sub {
	case "keygen":
		_, err := env.Keygen(ctx)
		return err
	case "render":
		return env.Render(ctx)
	case "init":
		var own, peer hapair.Identity
		if bundlePath != "" {
			b, err := hapair.LoadBundle(bundlePath)
			if err != nil {
				return err
			}
			own, peer = b.B, b.A
		} else if own, peer, err = id.identities(); err != nil {
			return err
		}
		_, err = env.Init(ctx, hapair.InitInput{Own: own, Peer: peer, Replace: replace})
		return err
	case "adopt":
		own, peer, err := id.identities()
		if err != nil {
			return err
		}
		fc, err := fence.config()
		if err != nil {
			return err
		}
		if !*dry && !yes {
			if !confirm(fmt.Sprintf("Convert this live node (%s) into node a of a pair? It keeps serving; MariaDB and MongoDB restart once.", own.Management)) {
				return errors.New("cancelled")
			}
		}
		return env.Adopt(ctx, hapair.AdoptInput{Own: own, Peer: peer, Fence: fc})
	case "bundle":
		if out == "" {
			return errors.New("ha bundle: --out FILE is required")
		}
		return env.MakeBundle(ctx, out)
	case "join":
		if bundlePath == "" {
			return errors.New("ha join: --bundle FILE is required")
		}
		b, err := hapair.LoadBundle(bundlePath)
		if err != nil {
			return err
		}
		return env.Join(ctx, hapair.JoinInput{Bundle: b, Replace: replace})
	}
	return nil
}

func confirm(q string) bool {
	fi, err := os.Stdin.Stat()
	if err != nil || fi.Mode()&os.ModeCharDevice == 0 {
		return false // not a terminal: --yes is required
	}
	fmt.Printf("%s [y/N] ", q)
	l, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	l = strings.ToLower(strings.TrimSpace(l))
	return l == "y" || l == "yes"
}

// haStatus pretty-prints the controller's status.
func haStatus(ctx context.Context) error {
	c := hactl.Control{}
	if !c.Paired() {
		fmt.Println("single node: no HA pair (" + hanode.Path + " does not exist)")
		return nil
	}
	st, stale, err := c.Status(ctx)
	if err != nil {
		return err
	}
	hapair.PrintStatus(os.Stdout, st, stale, time.Now())
	return nil
}

// idFlags are a node's and its peer's identity.
type idFlags struct {
	node, hostname, peerHostname, peerWG string
	mgmt, transit, loopback, link        string
	pMgmt, pTransit, pLoopback, pLink    string
	vmid, peerVMID                       int
}

func (f *idFlags) register(fs *flag.FlagSet, adopt bool) {
	def := ""
	if adopt {
		def = "a"
	}
	fs.StringVar(&f.node, "node", def, "this node's id in the pair: a (the node the pair is made from) or b")
	fs.StringVar(&f.hostname, "hostname", "", "this node's host name (default: the system's)")
	fs.StringVar(&f.mgmt, "management", "", "this node's own management address")
	fs.StringVar(&f.transit, "transit", "", "this node's transit address (its OSPF router ID)")
	fs.StringVar(&f.loopback, "loopback", "", "this node's BGP loopback /32 address")
	fs.StringVar(&f.link, "link", "", "this node's address inside the pair link (WireGuard ha0)")
	fs.IntVar(&f.vmid, "vmid", 0, "this node's Proxmox VM id")
	fs.StringVar(&f.peerHostname, "peer-hostname", "", "the peer's host name")
	fs.StringVar(&f.pMgmt, "peer-management", "", "the peer's management address")
	fs.StringVar(&f.pTransit, "peer-transit", "", "the peer's transit address")
	fs.StringVar(&f.pLoopback, "peer-loopback", "", "the peer's BGP loopback address")
	fs.StringVar(&f.pLink, "peer-link", "", "the peer's pair link address")
	fs.IntVar(&f.peerVMID, "peer-vmid", 0, "the peer's Proxmox VM id")
	fs.StringVar(&f.peerWG, "peer-wireguard-key", "", "the peer's WireGuard public key (ha keygen on the peer prints it)")
}

func (f *idFlags) identities() (own, peer hapair.Identity, err error) {
	var errs []string
	addr := func(name, v string) netip.Addr {
		a, e := netip.ParseAddr(strings.TrimSpace(v))
		if e != nil || !a.Is4() {
			errs = append(errs, fmt.Sprintf("--%s: an IPv4 address is required", name))
		}
		return a
	}
	host := f.hostname
	if host == "" {
		host, _ = os.Hostname()
	}
	own = hapair.Identity{ID: hanode.ID(f.node), Hostname: host, Management: addr("management", f.mgmt), Transit: addr("transit", f.transit),
		Loopback: addr("loopback", f.loopback), Link: addr("link", f.link), VMID: f.vmid}
	pid := hanode.B
	if own.ID == hanode.B {
		pid = hanode.A
	}
	peer = hapair.Identity{ID: pid, Hostname: f.peerHostname, Management: addr("peer-management", f.pMgmt), Transit: addr("peer-transit", f.pTransit),
		Loopback: addr("peer-loopback", f.pLoopback), Link: addr("peer-link", f.pLink), VMID: f.peerVMID, WireGuardKey: strings.TrimSpace(f.peerWG)}
	if own.ID != hanode.A && own.ID != hanode.B {
		errs = append(errs, "--node: a or b")
	}
	if len(errs) > 0 {
		return own, peer, errors.New(strings.Join(errs, "; "))
	}
	return own, peer, nil
}

// fenceFlags are the Proxmox fencing settings. The token secret is never a
// flag: it comes from a file.
type fenceFlags struct {
	env, apiURL, node, tokenID, secretFile, fingerprint string
}

func (f *fenceFlags) register(fs *flag.FlagSet) {
	fs.StringVar(&f.env, "fence-env", "", "a KEY=VALUE file with PVE_API_URL, PVE_NODE, PVE_TOKEN_ID, PVE_TOKEN_SECRET, PVE_CERT_SHA256 (flags override it)")
	fs.StringVar(&f.apiURL, "fence-api-url", "", "the Proxmox API, https://HOST:8006")
	fs.StringVar(&f.node, "fence-node", "", "the Proxmox node the peer VM runs on")
	fs.StringVar(&f.tokenID, "fence-token-id", "", "the API token, USER@REALM!TOKENID")
	fs.StringVar(&f.secretFile, "fence-secret-file", "", "a file holding the token's secret (never on the command line)")
	fs.StringVar(&f.fingerprint, "fence-fingerprint", "", "SHA-256 fingerprint of the Proxmox API certificate")
}

func (f *fenceFlags) config() (ha.FenceConfig, error) {
	var fc ha.FenceConfig
	if f.env != "" {
		kv, err := readEnvFile(f.env)
		if err != nil {
			return fc, err
		}
		fc = ha.FenceConfig{APIURL: kv["PVE_API_URL"], Node: kv["PVE_NODE"], TokenID: kv["PVE_TOKEN_ID"], Secret: kv["PVE_TOKEN_SECRET"], Fingerprint: kv["PVE_CERT_SHA256"]}
	}
	set := func(dst *string, v string) {
		if v != "" {
			*dst = v
		}
	}
	set(&fc.APIURL, f.apiURL)
	set(&fc.Node, f.node)
	set(&fc.TokenID, f.tokenID)
	set(&fc.Fingerprint, f.fingerprint)
	if f.secretFile != "" {
		b, err := os.ReadFile(f.secretFile)
		if err != nil {
			return fc, err
		}
		fc.Secret = strings.TrimSpace(string(b))
	}
	return fc, nil
}

// readEnvFile reads KEY=VALUE lines (# comments, optional quotes).
func readEnvFile(path string) (map[string]string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, l := range strings.Split(string(b), "\n") {
		l = strings.TrimSpace(l)
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		k, v, ok := strings.Cut(l, "=")
		if !ok {
			continue
		}
		out[strings.TrimSpace(strings.TrimPrefix(k, "export "))] = strings.Trim(strings.TrimSpace(v), `"'`)
	}
	return out, nil
}
