package hapair

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/goccy/go-yaml"

	"github.com/Easy5GCore/EasyOpen5GS/internal/ha"
	"github.com/Easy5GCore/EasyOpen5GS/internal/hadb"
	"github.com/Easy5GCore/EasyOpen5GS/internal/hanode"
	"github.com/Easy5GCore/EasyOpen5GS/internal/network"
)

// BundleVersion is the format of the pair bundle.
const BundleVersion = 1

// Bundle is everything node b needs from node a, in one file (0600) that
// goes from a to b out of band (scp) and is deleted after the join: the
// operator never types a secret.
type Bundle struct {
	Version int       `yaml:"version"`
	Product string    `yaml:"product"`
	Created time.Time `yaml:"created"`
	// A is the node the bundle was made on (the active one), B the node
	// it is for.
	A Identity `yaml:"node_a"`
	B Identity `yaml:"node_b"`
	// Transit is node a's transit interface and prefix length: node b
	// puts its own transit address on the same interface before its files
	// are rendered (the pair link runs over it).
	TransitInterface string `yaml:"transit_interface"`
	TransitPrefixLen int    `yaml:"transit_prefix_len"`
	// UpstreamRID is the pair's upstream router (node a's upstream_rid).
	UpstreamRID netip.Addr `yaml:"upstream_rid"`
	// Floating are the pair's floating /32s (node a's): node b refuses
	// to join while a router outside the pair announces one.
	Floating []netip.Addr `yaml:"floating"`
	// Secrets.
	PairKey       string `yaml:"pair_key"`
	ReplPassword  string `yaml:"mariadb_repl_password"`
	AdminPassword string `yaml:"mariadb_admin_password"`
	// KEK is the key-encryption key of the replicated secret store, hex:
	// node b seals it with its own host key.
	KEK string `yaml:"kek"`
	// CoreCA is the core's Diameter CA: both nodes issue from it.
	CoreCACert string `yaml:"core_ca_cert"`
	CoreCAKey  string `yaml:"core_ca_key"`
}

// Validate checks the bundle's shape (not the host it is used on).
func (b Bundle) Validate() error {
	if b.Version != BundleVersion {
		return fmt.Errorf("bundle version %d: this build reads version %d", b.Version, BundleVersion)
	}
	if b.Product != "easyopen5gs" {
		return fmt.Errorf("bundle of %q, not of EasyOpen5GS", b.Product)
	}
	// node_a is the active node the bundle was made on and node_b the
	// node that joins: node a and node b at the first pairing, either way
	// round when a failed node is replaced (ReplacePeer).
	if b.A.ID == b.B.ID || (b.A.ID != hanode.A && b.A.ID != hanode.B) || (b.B.ID != hanode.A && b.B.ID != hanode.B) {
		return errors.New("bundle: node_a and node_b must be the pair's nodes a and b")
	}
	if err := checkPair(b.B, b.A); err != nil {
		return fmt.Errorf("bundle: %w", err)
	}
	if _, err := ParseWireGuardKey(b.B.WireGuardKey); err != nil {
		return fmt.Errorf("bundle: node b's WireGuard public key: %w", err)
	}
	if !b.UpstreamRID.Is4() || b.UpstreamRID == b.A.Transit || b.UpstreamRID == b.B.Transit {
		return fmt.Errorf("bundle: upstream_rid %q: want the pair's upstream router ID (make the bundle again on node a)", b.UpstreamRID)
	}
	if len(b.Floating) == 0 {
		return errors.New("bundle: no floating address (make the bundle on the active node a)")
	}
	for _, a := range b.Floating {
		if !a.Is4() {
			return fmt.Errorf("bundle: floating address %s: want IPv4", a)
		}
	}
	if !ifaceRe.MatchString(b.TransitInterface) || b.TransitPrefixLen < 8 || b.TransitPrefixLen > 31 {
		return fmt.Errorf("bundle: transit interface %q /%d", b.TransitInterface, b.TransitPrefixLen)
	}
	if k, err := hex.DecodeString(b.PairKey); err != nil || len(k) != ha.KeySize {
		return errors.New("bundle: pair_key: want 64 hex characters")
	}
	if b.ReplPassword == "" || b.AdminPassword == "" {
		return errors.New("bundle: the MariaDB replication passwords are missing")
	}
	if k, err := hex.DecodeString(b.KEK); err != nil || len(k) != 32 {
		return errors.New("bundle: kek: want 64 hex characters")
	}
	if !strings.Contains(b.CoreCACert, "BEGIN CERTIFICATE") || !strings.Contains(b.CoreCAKey, "PRIVATE KEY") {
		return errors.New("bundle: the core CA is missing")
	}
	return nil
}

var ifaceRe = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,15}$`)

// LoadBundle reads a bundle file (mode 0600 required).
func LoadBundle(path string) (Bundle, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return Bundle{}, err
	}
	if fi.Mode().Perm()&0o077 != 0 {
		return Bundle{}, fmt.Errorf("%s: mode %04o: a bundle holds secrets, want 0600", path, fi.Mode().Perm())
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return Bundle{}, err
	}
	var b Bundle
	if err := yaml.Unmarshal(raw, &b); err != nil {
		return Bundle{}, fmt.Errorf("%s: %w", path, err)
	}
	return b, b.Validate()
}

func marshalBundle(b Bundle) ([]byte, error) {
	y, err := yaml.Marshal(b)
	if err != nil {
		return nil, err
	}
	return append([]byte("# EasyOpen5GS HA pair bundle. SECRETS INSIDE: copy it to node b only (scp),\n"+
		"# run `easyopen5gs-agent ha join --bundle FILE` there, then delete every copy.\n"), y...), nil
}

// transitInterface finds the interface that carries addr in the persistent
// networkd files, and the prefix length.
func (r *run) transitInterface(addr netip.Addr) (string, int, error) {
	ents, err := os.ReadDir(r.path(NetworkDir))
	if err != nil {
		return "", 0, err
	}
	for _, e := range ents {
		name := e.Name()
		if !strings.HasPrefix(name, network.FilePrefix) || !strings.HasSuffix(name, ".network") {
			continue
		}
		b, err := r.read(filepath.Join(NetworkDir, name))
		if err != nil {
			return "", 0, err
		}
		for _, m := range addressLine.FindAllStringSubmatch(string(b), -1) {
			if p, err := netip.ParsePrefix(m[1]); err == nil && p.Addr() == addr {
				return linkOf(name), p.Bits(), nil
			}
		}
	}
	return "", 0, fmt.Errorf("no networkd file of this node carries its transit address %s", addr)
}

// MakeBundle (node a) writes the bundle for node b to out (0600).
func (e *Env) MakeBundle(ctx context.Context, out string) error {
	var b Bundle
	steps := []step{
		{name: "Read this node's identity and the pair's secrets", do: func(ctx context.Context, r *run) error {
			n, err := hanode.Load(r.path(hanode.Path))
			if err != nil {
				return fmt.Errorf("node identity: %w", err)
			}
			if n.ID != hanode.A {
				// Node b makes a bundle only as the active node, for the
				// replacement of a failed node a (ReplacePeer).
				if st, fresh, err := r.env.Status(); err != nil || !fresh || st.Role != ha.RoleActive {
					return fmt.Errorf("this is node %s: make the bundle on node a (the active node), or on the active node that replaces its failed peer", n.ID)
				}
			}
			pub, err := r.ownWireGuardPublic()
			if err != nil {
				return fmt.Errorf("this node's WireGuard key: %w", err)
			}
			b.A, b.B = Identities(n, pub)
			if err := checkPair(b.A, b.B); err != nil {
				return err
			}
			if !n.UpstreamRID.IsValid() {
				return fmt.Errorf("%s has no upstream_rid: set it with `easyopen5gs-agent ha set-upstream --upstream-rid ROUTER-ID`", hanode.Path)
			}
			b.UpstreamRID = n.UpstreamRID
			if b.Floating, err = r.floatingSet(n); err != nil {
				return err
			}
			if b.TransitInterface, b.TransitPrefixLen, err = r.transitInterface(n.Transit); err != nil {
				return err
			}
			pk, err := r.read(ha.PairKeyFile)
			if err != nil {
				return fmt.Errorf("pair key: %w", err)
			}
			b.PairKey = strings.TrimSpace(string(pk))
			for name, dst := range map[string]*string{hadb.SecretRepl: &b.ReplPassword, hadb.SecretAdmin: &b.AdminPassword} {
				v, err := r.read(hadb.SecretPath(name))
				if err != nil {
					return fmt.Errorf("MariaDB %s password: %w (run ha adopt first)", name, err)
				}
				*dst = strings.TrimSpace(string(v))
			}
			kek, err := e.KEK.Read(ctx)
			if err != nil {
				return fmt.Errorf("the key-encryption key: %w", err)
			}
			b.KEK = normalizeKEK(kek)
			clear(kek)
			ca, err := r.read(CoreCACert)
			if err != nil {
				return fmt.Errorf("core CA: %w", err)
			}
			key, err := r.read(CoreCAKey)
			if err != nil {
				return fmt.Errorf("core CA key: %w", err)
			}
			b.CoreCACert, b.CoreCAKey = string(ca), string(key)
			b.Version, b.Product, b.Created = BundleVersion, "easyopen5gs", e.Now().UTC().Round(time.Second)
			if err := b.Validate(); err != nil {
				return err
			}
			r.note("node a: %s, node b: %s, transit interface %s", b.A.Management, b.B.Management, b.TransitInterface)
			r.note("secrets: pair key, MariaDB replication and admin passwords, key-encryption key, core CA (not shown)")
			return nil
		}},
		{name: "Write the bundle", do: func(ctx context.Context, r *run) error {
			data, err := marshalBundle(b)
			if err != nil {
				return err
			}
			// The bundle is written where asked, outside Root (a path
			// the operator chose).
			if r.dry {
				r.note("would write %s (0600 root): copy it to node b with scp, then delete it", out)
				return nil
			}
			if err := os.WriteFile(out+".new", data, 0o600); err != nil {
				return err
			}
			if err := os.Chmod(out+".new", 0o600); err != nil {
				return err
			}
			if err := os.Rename(out+".new", out); err != nil {
				return err
			}
			r.note("wrote %s (0600 root): copy it to node b with scp (it never travels in the clear otherwise), then delete it", out)
			return nil
		}},
	}
	return e.runSteps(ctx, "EasyOpen5GS HA: pair bundle for node b", steps)
}

// normalizeKEK is a KEK as 64 hex characters (it is stored raw or as hex).
func normalizeKEK(b []byte) string {
	if len(b) == 32 {
		return hex.EncodeToString(b)
	}
	return strings.ToLower(strings.TrimSpace(string(b)))
}
