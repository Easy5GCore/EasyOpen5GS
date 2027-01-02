package core

import (
	"bytes"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"text/template"
)

//go:embed all:templates
var templates embed.FS

// Rendered file paths.
const (
	NetdevPath  = "/etc/systemd/network/99-open5gs.netdev"
	NetworkPath = "/etc/systemd/network/99-open5gs.network"
	SysctlPath  = "/etc/sysctl.d/90-easyopen5gs.conf"
	NATPath     = "/etc/easyopen5gs/ue-nat.nft"
	NATUnitPath = "/etc/systemd/system/" + NATUnit

	// UPFDropInPath gives the UPF what its data-plane backend needs (always
	// written, so switching the backend back takes the capability away).
	UPFDropInPath = "/etc/systemd/system/open5gs-upfd.service.d/20-easyopen5gs-upf.conf"
)

// natRule masquerades one UE pool out of the egress interface.
type natRule struct {
	DNN, Subnet, Interface string
}

// renderData is what the templates see.
type renderData struct {
	Site         Site
	MCC, MNC     string
	Has4G, Has5G bool
	TACs         []int
	Slices       []Slice
	DNNs         []DNN
	DNS          []string // every DNN's servers, first seen first (SMF has one list; SMFDNS)
	MTU          int      // the smallest DNN MTU (SMF and ogstun have one)
	PCSCF        []string // every DNN's P-CSCFs (SMF has one list)
	S2b          *EPDGS2b // smf.s2b: nil unless an S2b peer option is on (and the IMS settings are)
	S2a          *TWAGS2a // smf.s2a: nil unless the TWAG is on and an S2a peer option is
	NAT          []natRule
	// Diameter files only: the NF, its peer and application, the identities
	// (TS 23.003 names in the EPC realm) and whether the Rx peer goes here.
	NF, Peer, App          string
	Identity, PeerIdentity string
	Realm                  string
	Rx                     bool
	AAA                    []AAAPeer
	ExtDir                 string
	// NATExempt are the destinations UE traffic reaches unNATed (EasyIMS).
	NATExempt []string
	// VoNR: the PCF's qosVoNR profile for voice over N5.
	VoNR bool
	// IMSFacing is the L2 IMS-facing address ("" none): the PCRF and the
	// SCP (5G) also listen there for EasyIMS.
	IMSFacing string
	// RmemMax and WmemMax are the net.core limits the sysctl drop-in sets
	// for the GTP-U socket buffers (0: it sets none).
	RmemMax, WmemMax int
	// DBURI is the MongoDB connection string of the NFs that read the
	// subscribers (db_uri): DefaultDBURI, or RenderOptions.DBURI.
	DBURI string
	// PLMNs are the served PLMNs: the primary first, then the additional
	// ones (the MME's gummei and tai, the AMF's guami, tai and
	// plmn_support, the NRF's serving list).
	PLMNs []ServedPLMN
}

// DefaultDBURI is the NFs' db_uri on a single node.
const DefaultDBURI = "mongodb://localhost/open5gs"

// HADBURI is the NFs' db_uri on a node of a high-availability pair: the
// node's own MongoDB, directly (no replica-set discovery, so the NFs never
// follow a primary to the peer node).
const HADBURI = "mongodb://127.0.0.1/open5gs?directConnection=true"

// RenderOptions are the node-local inputs of a render (the Site is the same
// on both nodes of a pair; these are not).
type RenderOptions struct {
	// DBURI replaces the NFs' db_uri ("": DefaultDBURI).
	DBURI string
}

// mapping is one template and where it goes.
type mapping struct {
	src, dst string
	units    []string
	nf, peer string // Diameter peer files
	app      string
}

// diameterPeers are the Diameter links of the EPC: S6a and Gx.
var diameterPeers = []struct{ nf, peer, app string }{
	{"mme", "hss", "S6a"},
	{"smf", "pcrf", "Gx"},
	{"hss", "mme", "S6a"},
	{"pcrf", "smf", "Gx"},
}

// layout lists the files of a normalized site in a fixed order.
func layout(s Site) []mapping {
	var m []mapping
	nfs := EnabledNFs(s.CoreType)
	for _, nf := range nfs {
		m = append(m, mapping{src: "open5gs/" + nf + ".yaml.tmpl", dst: "/etc/open5gs/" + nf + ".yaml", units: []string{Unit(nf)}})
	}
	// Diameter files exist only with the EPC. In 5G-only the SMF has no Gx
	// peer and smf.yaml omits its freeDiameter key (see smf.yaml.tmpl).
	// open5gs-smfd 2.8 starts cleanly without it (lab-verified).
	for _, d := range diameterPeers {
		if slices.Contains(nfs, d.nf) && slices.Contains(nfs, d.peer) {
			m = append(m, mapping{src: "freeDiameter/peer.conf.tmpl", dst: "/etc/freeDiameter/" + d.nf + ".conf",
				units: []string{Unit(d.nf)}, nf: d.nf, peer: d.peer, app: d.app})
		}
	}
	tun := []string{"systemd-networkd.service", Unit("upf")}
	m = append(m,
		mapping{src: "networkd/99-open5gs.netdev.tmpl", dst: NetdevPath, units: tun},
		mapping{src: "networkd/99-open5gs.network.tmpl", dst: NetworkPath, units: tun},
		mapping{src: "sysctl/90-easyopen5gs.conf.tmpl", dst: SysctlPath, units: []string{"systemd-sysctl.service"}},
		mapping{src: "nftables/ue-nat.nft.tmpl", dst: NATPath, units: []string{NATUnit}},
		mapping{src: "systemd/" + NATUnit, dst: NATUnitPath, units: []string{NATUnit}},
	)
	return m
}

var reYAMLPlain = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9 ._()/-]*[A-Za-z0-9.)]$|^[A-Za-z]$`)

// yamlScalar renders s bare when that is unambiguous, else double-quoted.
func yamlScalar(s string) string {
	switch strings.ToLower(s) {
	case "y", "n", "yes", "no", "on", "off", "true", "false", "null":
	default:
		if reYAMLPlain.MatchString(s) {
			return s
		}
	}
	b, _ := json.Marshal(s)
	return string(b)
}

func funcs(s Site, m addrMap) template.FuncMap {
	addr := m.addr
	name := func(nf, role string) (string, error) {
		if _, err := m.addr(nf, role); err != nil {
			return "", err
		}
		return NameOf(s, nf, role), nil
	}
	return template.FuncMap{
		// cpuList is a YAML flow list of CPU numbers: [4, 5, 6, 7].
		"cpuList": func(c []int) string {
			parts := make([]string, len(c))
			for i, v := range c {
				parts[i] = strconv.Itoa(v)
			}
			return "[" + strings.Join(parts, ", ") + "]"
		},
		// addr is the IP literal an NF's role listens on. Only freeDiameter's
		// ListenOn uses it: it accepts no host name.
		"addr": addr,
		// name is the DNS name of an NF's role (BIND resolves it to addr);
		// every Open5GS listener and client reference uses it.
		"name": name,
		"port": func(role string) (int, error) {
			if p, ok := rolePorts[role]; ok {
				return p, nil
			}
			return 0, fmt.Errorf("unknown role %q", role)
		},
		"sbiURI": func(nf string) (string, error) {
			n, err := name(nf, "sbi")
			return "http://" + n + ":" + strconv.Itoa(rolePorts["sbi"]), err
		},
		"tacs": func(t []int) string {
			if len(t) == 1 {
				return strconv.Itoa(t[0])
			}
			s := make([]string, len(t))
			for i, v := range t {
				s[i] = strconv.Itoa(v)
			}
			return "[" + strings.Join(s, ", ") + "]"
		},
		"yq":    yamlScalar,
		"upper": strings.ToUpper,
		"join":  strings.Join,
		"prefixLen": func(cidr string) (int, error) {
			p, ok := parseV4Prefix(cidr)
			if !ok {
				return 0, fmt.Errorf("bad prefix %q", cidr)
			}
			return p.Bits(), nil
		},
	}
}

// newRenderData derives the template data from a normalized site.
func newRenderData(s Site) renderData {
	d := renderData{
		Site: s, MCC: s.Identity.MCC, MNC: s.Identity.MNC, Realm: ZoneEPC(s),
		Has4G: has4G(s.CoreType), Has5G: has5G(s.CoreType),
		TACs: s.Identity.TACs, PLMNs: ServedPLMNs(s), Slices: s.Identity.Slices, DNNs: s.DNNs,
		ExtDir: Build.FDExtDir, NATExempt: natExempt(s), VoNR: imsOn(s) && s.IMS.N5 && has5G(s.CoreType),
		IMSFacing: IMSFacingAddress(s),
	}
	if imsOn(s) && s.IMS.EPDGS2b.On() {
		o := *s.IMS.EPDGS2b
		if o.PathFailureHold > 0 && o.EchoInterval == 0 {
			o.EchoInterval = 60
		}
		d.S2b = &o
	}
	if TWAGOn(s) && s.TWAG.S2a.On() {
		o := *s.TWAG.S2a
		if o.PathFailureHold > 0 && o.EchoInterval == 0 {
			o.EchoInterval = 60
		}
		d.S2a = &o
	}
	d.RmemMax, d.WmemMax = sysctlBufferLimits(s)
	d.DNS = SMFDNS(s)
	for _, dn := range s.DNNs {
		for _, a := range pcscfOf(s, dn) {
			if !slices.Contains(d.PCSCF, a) {
				d.PCSCF = append(d.PCSCF, a)
			}
		}
		if dn.NAT {
			d.NAT = append(d.NAT, natRule{DNN: dn.Name, Subnet: dn.Subnet, Interface: s.Network.NATInterface})
		}
	}
	// The SMF has one MTU for every DNN: the smallest fits them all.
	for i, dn := range s.DNNs {
		if i == 0 || dn.MTU < d.MTU {
			d.MTU = dn.MTU
		}
	}
	return d
}

// Render produces every file of the site: the enabled NFs' YAML, the
// Diameter peer files, ogstun, sysctl, the UE NAT and the DNS (BIND
// configuration and zones, the resolver routing, the NFs' start-order
// drop-ins; zone serials are 1 until WithSerial). It refuses a site
// with validation errors (host checks are the caller's job: Validate with
// HostFacts first). A NAT'd DNN needs a resolved NATInterface (Resolve).
func Render(s Site) ([]File, error) { return RenderWith(s, RenderOptions{}) }

// RenderWith is Render with node-local options.
func RenderWith(s Site, o RenderOptions) ([]File, error) {
	s = s.Clone()
	Normalize(&s)
	var errs []string
	for _, p := range Validate(s, HostFacts{}) {
		if p.Severity == SeverityError {
			errs = append(errs, p.Field+": "+p.Message)
		}
	}
	if len(errs) > 0 {
		return nil, fmt.Errorf("site is not valid: %s", strings.Join(errs, "; "))
	}
	am := newAddrMap(s)
	base := newRenderData(s)
	base.DBURI = DefaultDBURI
	if o.DBURI != "" {
		base.DBURI = o.DBURI
	}
	var out []File
	for _, m := range layout(s) {
		b, err := fs.ReadFile(templates, path.Join("templates", m.src))
		if err != nil {
			return nil, fmt.Errorf("template %s: %w", m.src, err)
		}
		content := string(b)
		if strings.HasSuffix(m.src, ".tmpl") {
			t := template.New(path.Base(m.src)).Delims("[[", "]]").Option("missingkey=error").Funcs(funcs(s, am))
			if strings.HasPrefix(m.src, "open5gs/") {
				common, err := fs.ReadFile(templates, "templates/open5gs/_common.tmpl")
				if err != nil {
					return nil, err
				}
				if _, err := t.New("_common").Parse(string(common)); err != nil {
					return nil, fmt.Errorf("template _common: %w", err)
				}
			}
			if _, err := t.Parse(content); err != nil {
				return nil, fmt.Errorf("template %s: %w", m.src, err)
			}
			data := base
			data.NF, data.Peer, data.App = m.nf, m.peer, m.app
			if m.nf != "" {
				data.Identity, data.PeerIdentity = DiameterIdentity(s, m.nf), DiameterIdentity(s, m.peer)
				data.Rx = m.nf == "pcrf" && rxPeer(s)
				data.AAA = nil
				if (m.nf == "hss" || m.nf == "smf") && aaaPeer(s) {
					data.AAA = AAAPeersOf(s)
				}
			}
			var buf bytes.Buffer
			if err := t.Execute(&buf, data); err != nil {
				return nil, fmt.Errorf("render %s: %w", m.dst, err)
			}
			content = buf.String()
		}
		if !strings.HasSuffix(content, "\n") {
			content += "\n"
		}
		out = append(out, File{Path: m.dst, Content: content, Mode: 0o644, Units: m.units})
	}
	out = append(out, dnsFiles(s, am)...)
	out = append(out, ntpFile(s))
	if s.SpeedTest.On() {
		out = append(out, File{Path: SpeedTestUnitPath, Content: renderSpeedTestUnit(s), Mode: 0o644, Units: []string{SpeedTestUnit}})
	}
	if s.IPerf.Enabled {
		out = append(out, File{Path: IPerfUnitPath, Content: renderIPerfUnit(s), Mode: 0o644, Units: []string{IPerfUnit}})
	}
	if slices.Contains(EnabledNFs(s.CoreType), "upf") {
		out = append(out, File{Path: UPFDropInPath, Content: renderUPFDropIn(s), Mode: 0o644, Units: []string{Unit("upf")}})
	}
	return out, nil
}

// renderUPFDropIn is the UPF's systemd drop-in: with the native backend,
// fixed N6 steering over several workers loads a socket-steering BPF
// program, which needs CAP_BPF where unprivileged BPF is off (Ubuntu's
// default). The socket backend needs nothing.
func renderUPFDropIn(s Site) string {
	if s.UPF.Native() {
		return "# Managed by EasyOpen5GS: the UPF's native data plane (core plan, UPF).\n" +
			"# Fixed N6 steering over several workers loads a socket-steering BPF program.\n" +
			"[Service]\nAmbientCapabilities=CAP_BPF\n"
	}
	return "# Managed by EasyOpen5GS: the UPF's socket data plane (core plan, UPF) needs no extra capability.\n[Service]\n"
}

// minSysctlBuffer is the least net.core.rmem_max / wmem_max the drop-in
// sets once a GTP-U buffer is configured.
const minSysctlBuffer = 4194304

// sysctlBufferLimits are the net.core.rmem_max and wmem_max the plan's
// GTP-U buffers need: the larger of 4 MiB and the largest configured size
// of the enabled UPF and SGW-U, or 0 when none of them sets that buffer.
func sysctlBufferLimits(s Site) (rmem, wmem int) {
	var rx, tx int
	for _, nf := range EnabledNFs(s.CoreType) {
		switch nf {
		case "upf":
			rx, tx = max(rx, s.UPF.ReceiveBuffer), max(tx, s.UPF.TransmitBuffer)
		case "sgwu":
			rx, tx = max(rx, s.SGWU.ReceiveBuffer), max(tx, s.SGWU.TransmitBuffer)
		}
	}
	if rx > 0 {
		rmem = max(minSysctlBuffer, rx)
	}
	if tx > 0 {
		wmem = max(minSysctlBuffer, tx)
	}
	return rmem, wmem
}
