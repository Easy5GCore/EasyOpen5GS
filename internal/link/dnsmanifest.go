package link

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/Easy5GCore/EasyCore-HA/hanode"
	"github.com/Easy5GCore/EasyOpen5GS/internal/cluster"
	"github.com/Easy5GCore/EasyOpen5GS/internal/core"
)

// The DNS manifest (GET /link/dns): every zone and record this core's BIND
// serves, with the facts they come from and the addresses the core asks
// from, so a central DNS server (EasyDNS) can serve the core's names. It is
// built from the plan in force (what BIND serves), never from a draft.

// DNSSchema names the DNS manifest's schema.
const DNSSchema = "easyopen5gs.dns/v1"

// DNSManifest is GET /link/dns.
type DNSManifest struct {
	SchemaID        string      `json:"schema" example:"easyopen5gs.dns/v1" doc:"The manifest's schema"`
	InstanceID      string      `json:"instance_id" example:"8d0c5a8e-3c1e-4a8e-9a43-1f0d6f5b2c11" doc:"This core's stable instance ID"`
	Revision        int64       `json:"revision" example:"7" doc:"Increases whenever the content changes (generated_at is not content); also every zone's SOA serial"`
	GeneratedAt     string      `json:"generated_at" example:"2026-12-17T08:00:00Z"`
	Product         DNSProduct  `json:"product"`
	Deployed        bool        `json:"deployed" doc:"A core plan has been deployed. false: dns, zones, facts and client_addresses are empty (BIND serves nothing of the core yet)"`
	Mode            string      `json:"mode" enum:"l2,l3" doc:"The core's network mode"`
	PLMN            PLMN        `json:"plmn"`
	Domains         CoreDomains `json:"domains"`
	DNS             DNSService  `json:"dns"`
	Zones           []DNSZone   `json:"zones" doc:"Exactly the zones BIND serves, in the order named.conf.local lists them"`
	Facts           DNSFacts    `json:"facts"`
	ClientAddresses []string    `json:"client_addresses" example:"[\"198.51.100.20\",\"192.0.2.20\",\"203.0.113.1\"]" doc:"Every address this core may send DNS queries from (management, transit, the NF and DNS /32s, BGP peering, L2 bindings, the host's interfaces): a central server answers host-local records only to these. On a high-availability pair: both nodes' management, transit, loopback and pair-link addresses (node a first), then the pair's service /32s, BGP update sources and L2 bindings, the same list in the same order on both nodes"`
	// APINodes are a pair's API endpoints (as in the core manifest).
	APINodes []CoreAPINode `json:"api_nodes" doc:"A high-availability pair's nodes: where each node's API answers and the CA it chains to, so EasyDNS can follow the active node (as in GET /link/manifest; not part of the content hash). Empty on a single node"`
	// Cluster is the whole stack's pairs for every product's HA page.
	Cluster *cluster.Model `json:"cluster,omitempty" required:"false" doc:"The EasyCore cluster as this core sees it (core, EasyIMS, ePDG and EasyDNS pairs), for every product's HA page (status: not part of the content hash or the ETag)"`
}

// DNSProduct names this appliance and the core it runs.
type DNSProduct struct {
	Name      string         `json:"name" example:"EasyOpen5GS"`
	Version   string         `json:"version" example:"1.0.0"`
	CoreBuild core.BuildInfo `json:"core_build"`
}

// DNSService is how this core's DNS works.
type DNSService struct {
	Mode        string       `json:"mode" enum:"local,easydns" example:"local" doc:"The plan's DNS mode (dns.mode): local, this core's BIND serves the zones; easydns, after the DNS page's handover, EasyDNS alone serves them and BIND is a forward-only cache for the core's own host (127.0.0.1, no zones)"`
	Servers     []string     `json:"servers,omitempty" required:"false" doc:"easydns mode: the EasyDNS name servers (ns1, ns2) the UEs get and BIND forwards to"`
	Listen      []string     `json:"listen" example:"[\"203.0.113.13\"]" doc:"Addresses BIND listens on besides the loopback (127.0.0.1, ::1); none in easydns mode"`
	Recursion   DNSRecursion `json:"recursion"`
	Delegations []Delegation `json:"delegations" doc:"NS delegations of the IMS zones to EasyIMS's DNS (as in the core manifest)"`
}

// DNSRecursion is who BIND resolves any name for.
type DNSRecursion struct {
	Enabled bool         `json:"enabled" doc:"BIND recurses: for this host and the clients, or for this host only to follow the IMS delegation"`
	Clients []string     `json:"clients" example:"[\"198.51.100.128/25\",\"10.45.0.0/24\"]" doc:"The clients ACL BIND renders (dns.clients, then the UE pools of the DNNs that hand out BIND's address, then the ePDG)"`
	UEDNS   []DNNServers `json:"ue_dns" doc:"The DNS servers each DNN hands its UEs"`
}

// DNNServers are the DNS servers a DNN hands out.
type DNNServers struct {
	DNN     string   `json:"dnn" example:"internet"`
	Servers []string `json:"servers" example:"[\"203.0.113.13\",\"9.9.9.9\"]"`
}

// DNSZone is one zone BIND serves.
type DNSZone struct {
	Name    string  `json:"name" example:"5gc.mnc001.mcc001.3gppnetwork.org" doc:"The zone (no trailing dot)"`
	Purpose string  `json:"purpose" enum:"core-5gc,core-epc,plmn-parent,plmn-pub-parent,local,ims" doc:"core-5gc and core-epc: the core's 3GPP zones; plmn-parent and plmn-pub-parent: the PLMN domains that delegate ims to EasyIMS; local: a zone of a local record; ims: an IMS zone from the records EasyIMS published (PUT /link/ims/dns), served by EasyDNS"`
	TTL     int     `json:"ttl" example:"300" doc:"The zone's default TTL (seconds)"`
	SOA     DNSSOA  `json:"soa"`
	Records []DNSRR `json:"records" doc:"Every record the zone file holds (the SOA aside), in its order"`
}

// DNSSOA is a zone's start of authority.
type DNSSOA struct {
	MName   string `json:"mname" example:"ns.5gc.mnc001.mcc001.3gppnetwork.org."`
	RName   string `json:"rname" example:"hostmaster.5gc.mnc001.mcc001.3gppnetwork.org."`
	Refresh int    `json:"refresh" example:"3600"`
	Retry   int    `json:"retry" example:"900"`
	Expire  int    `json:"expire" example:"604800"`
	Minimum int    `json:"minimum" example:"300" doc:"The negative-caching TTL"`
	Serial  int64  `json:"serial" example:"7" doc:"The manifest's revision: increases whenever any zone's content changes (this core's own BIND numbers its files YYYYMMDDnn)"`
}

// DNSRR is one record.
type DNSRR struct {
	Name   string `json:"name" example:"amf.5gc.mnc001.mcc001.3gppnetwork.org." doc:"The owner (FQDN with a trailing dot)"`
	Type   string `json:"type" enum:"A,AAAA,NS,CNAME,SRV,NAPTR,TXT,MX,PTR" example:"A"`
	TTL    int    `json:"ttl" example:"300"`
	RData  string `json:"rdata" example:"203.0.113.8" doc:"Presentation form; names are absolute (trailing dot)"`
	Rule   string `json:"rule" example:"nf.address" doc:"The stable ID of what made the record: nf.address, nf.ran-binding, nf.metrics, mme.gummei, amf.guami, epc.apn, epc.gw-alias, ims.delegation, epdg.name, local.record, zone.ns (the zone's name server and its glue), zone.child (a core zone inside a PLMN parent), ims.zone (a record EasyIMS published), local.override (a local record that answers one of the core's own names with another address), nf.hand-edit (a name a hand edit of an NF file needs)"`
	Reason string `json:"reason" example:"AMF address (network.l3.nf_addresses.amf)" doc:"Why, in words, with the plan field it comes from"`
	Scope  string `json:"scope" enum:"global,host-local" example:"global" doc:"host-local: the address is a loopback (127.0.0.0/8, ::1), meaningful only on this core: answer it only to client_addresses"`
}

// DNSFacts are the plan facts the zones come from.
type DNSFacts struct {
	NFs          []DNSNF          `json:"nfs" doc:"Every network function EasyOpen5GS knows, enabled or not"`
	RANBindings  []DNSRANBinding  `json:"ran_bindings" doc:"The RAN-facing listeners (S1-MME, S1-U, N2, N3)"`
	DNNs         []DNSDNN         `json:"dnns"`
	IMS          DNSIMS           `json:"ims"`
	LocalRecords []core.DNSRecord `json:"local_records" doc:"The plan's local records (dns.records)"`
}

// DNSNF is a network function's name and address.
type DNSNF struct {
	NF      string `json:"nf" example:"amf"`
	FQDN    string `json:"fqdn" example:"amf.5gc.mnc001.mcc001.3gppnetwork.org"`
	Address string `json:"address" example:"203.0.113.8" doc:"Where it listens (empty: none in the plan)"`
	Enabled bool   `json:"enabled" doc:"The core type runs it"`
}

// DNSRANBinding is a RAN-facing listener.
type DNSRANBinding struct {
	NF        string `json:"nf" example:"amf"`
	Interface string `json:"interface" example:"N2" doc:"S1-MME, S1-U, N2 or N3"`
	FQDN      string `json:"fqdn" example:"n2.amf.5gc.mnc001.mcc001.3gppnetwork.org"`
	Address   string `json:"address" example:"203.0.113.8"`
}

// DNSDNN is a data network's addressing and DNS.
type DNSDNN struct {
	Name     string   `json:"name" example:"internet"`
	IPv4Pool string   `json:"ipv4_pool" example:"10.45.0.0/24"`
	IPv6Pool string   `json:"ipv6_pool" example:"" doc:"Empty: the core hands out IPv4 only"`
	DNS      []string `json:"dns" example:"[\"9.9.9.9\"]"`
	Purpose  string   `json:"purpose" enum:",ims,ut" doc:"empty: data; ims: IMS signalling; ut: XCAP/Ut"`
}

// DNSIMS is what the IMS settings add to DNS while they are on.
type DNSIMS struct {
	Enabled bool   `json:"enabled"`
	DNS     string `json:"dns" example:"192.0.2.72" doc:"EasyIMS's DNS server (the ims subdomain's delegation); empty while off"`
	EPDG    string `json:"epdg" example:"192.0.2.50" doc:"The ePDG's address (epdg.epc.mnc<MNC>.mcc<MCC>.pub.3gppnetwork.org); empty while off"`
	// EPDGAll lists every address the ePDG name answers with (ims.epdg then
	// ims.epdg_swu); absent unless extra SWu addresses are set. epdg stays.
	EPDGAll []string `json:"epdg_all,omitempty" required:"false" doc:"Every address the ePDG name answers with (the ePDG address, then the extra SWu addresses); absent while only the ePDG address is set"`
}

// DNSManifestInput is what the DNS manifest is built from.
type DNSManifestInput struct {
	// Site is the plan in force; Deployed is false before the first
	// deployment (Site then only gives the PLMN and the mode).
	Site       core.Site
	Deployed   bool
	Host       core.HostFacts
	InstanceID string
	Version    string
	Build      core.BuildInfo
	Revision   int64
	Now        time.Time
	// Pair is this node's high-availability identity (nil on a single
	// node): the client addresses are then both nodes'.
	Pair *hanode.Node
	// APINodes are the pair's API endpoints (nil on a single node).
	APINodes []CoreAPINode
	// IMS is the publication of EasyIMS served as the ims zones (nil:
	// none, the ims subdomain stays delegated to EasyIMS's DNS).
	IMS *IMSDNSDoc
	// Live are the names hand edits of the NF files need (core.LiveNames).
	Live []core.LiveName
}

// BuildDNSManifest describes the core's DNS. It is pure: the same input
// gives the same manifest.
func BuildDNSManifest(in DNSManifestInput) DNSManifest {
	s := in.Site.Clone()
	core.Normalize(&s)
	m := DNSManifest{SchemaID: DNSSchema, InstanceID: in.InstanceID, Revision: in.Revision, GeneratedAt: in.Now.UTC().Format(time.RFC3339),
		Product: DNSProduct{Name: "EasyOpen5GS", Version: in.Version, CoreBuild: in.Build}, Deployed: in.Deployed, Mode: s.Network.Mode,
		PLMN:    PLMN{MCC: s.Identity.MCC, MNC: s.Identity.MNC},
		Domains: CoreDomains{EPC: core.ZoneEPC(s), FiveGC: core.Zone5GC(s), IMS: core.ZoneIMS(s)},
		DNS: DNSService{Mode: core.DNSMode(s), Listen: []string{}, Delegations: []Delegation{},
			Recursion: DNSRecursion{Clients: []string{}, UEDNS: []DNNServers{}}},
		Zones:           []DNSZone{},
		Facts:           DNSFacts{NFs: []DNSNF{}, RANBindings: []DNSRANBinding{}, DNNs: []DNSDNN{}, LocalRecords: []core.DNSRecord{}},
		ClientAddresses: []string{},
		APINodes:        apiNodes(in.APINodes),
	}
	if !in.Deployed {
		return m
	}
	if !core.EasyDNSMode(s) {
		m.DNS.Listen = core.BindListen(s)
	} else {
		m.DNS.Servers = core.EasyDNSServers(s)
	}
	m.DNS.Recursion.Enabled, m.DNS.Recursion.Clients = core.BindRecursion(s)
	for _, d := range s.DNNs {
		m.DNS.Recursion.UEDNS = append(m.DNS.Recursion.UEDNS, DNNServers{DNN: d.Name, Servers: orEmpty(core.DNNDNS(s, d))})
	}
	m.DNS.Delegations = imsDelegations(s)

	for _, z := range core.DNSZones(s) {
		dz := DNSZone{Name: z.Name, Purpose: z.Purpose, TTL: z.TTL, Records: []DNSRR{},
			SOA: DNSSOA{MName: z.SOA.MName, RName: z.SOA.RName, Refresh: z.SOA.Refresh, Retry: z.SOA.Retry, Expire: z.SOA.Expire,
				Minimum: z.SOA.Minimum, Serial: in.Revision}}
		for _, r := range z.Records {
			scope := "global"
			if ip, err := netip.ParseAddr(r.RData); err == nil && r.Type == "A" && ip.IsLoopback() {
				scope = "host-local"
			}
			ttl := z.TTL
			if r.TTL > 0 {
				ttl = r.TTL
			}
			dz.Records = append(dz.Records, DNSRR{Name: r.Name, Type: r.Type, TTL: ttl, RData: r.RData, Rule: r.Rule, Reason: r.Reason, Scope: scope})
		}
		m.Zones = append(m.Zones, dz)
	}

	// Facts.
	enabled := core.EnabledNFs(s.CoreType)
	for _, nf := range core.AllNFs() {
		m.Facts.NFs = append(m.Facts.NFs, DNSNF{NF: nf, FQDN: core.NameOf(s, nf, ""), Address: core.NFAddress(s, nf, "sbi"),
			Enabled: slices.Contains(enabled, nf)})
	}
	for _, l := range core.Listeners(s) {
		if l.RAN == "" || slices.ContainsFunc(m.Facts.RANBindings, func(b DNSRANBinding) bool { return b.FQDN == l.Name }) {
			continue
		}
		m.Facts.RANBindings = append(m.Facts.RANBindings, DNSRANBinding{NF: l.NF, Interface: l.RAN, FQDN: l.Name, Address: l.Address})
	}
	for _, d := range s.DNNs {
		m.Facts.DNNs = append(m.Facts.DNNs, DNSDNN{Name: d.Name, IPv4Pool: d.Subnet, DNS: orEmpty(d.DNS), Purpose: d.Purpose})
	}
	if s.IMS.Enabled {
		m.Facts.IMS = DNSIMS{Enabled: true, DNS: s.IMS.DNS, EPDG: s.IMS.EPDG}
		if len(s.IMS.EPDGSWu) > 0 {
			m.Facts.IMS.EPDGAll = core.EPDGSWuAddresses(s)
		}
	}
	m.Facts.LocalRecords = append(m.Facts.LocalRecords, s.DNS.Records...)
	m.ClientAddresses = clientAddresses(s, in.Host, in.Pair)
	withLiveNames(&m, in.Live)
	withIMSZones(&m, in.IMS)
	return m
}

func orEmpty(l []string) []string {
	if l == nil {
		return []string{}
	}
	return slices.Clone(l)
}

// clientAddresses are the addresses the core's DNS queries may come from:
// the management address, the transit address, every service /32 (L3),
// the BGP peering addresses, the L2 bindings, then the host's interfaces.
// No loopback or link-local address; each once.
//
// On a high-availability pair the list is the pair's, identical on both
// nodes (so the content hash and the revision survive a failover, and
// EasyDNS's per-core view matches either node at once): both nodes'
// management, transit, loopback and pair-link addresses, node a first,
// then what the replicated site gives (service /32s, BGP update sources,
// L2 bindings). This node's own host facts (its interfaces, the BGP
// peering address derived from them) are left out: the identities cover
// them.
func clientAddresses(s core.Site, h core.HostFacts, pair *hanode.Node) []string {
	out := []string{}
	add := func(a string) {
		if p, err := netip.ParsePrefix(a); err == nil {
			a = p.Addr().String()
		}
		ip, err := netip.ParseAddr(a)
		if err != nil || ip.IsLoopback() || ip.IsUnspecified() || ip.IsLinkLocalUnicast() {
			return
		}
		if a = ip.String(); !slices.Contains(out, a) {
			out = append(out, a)
		}
	}
	n := core.Network(s)
	if pair != nil {
		a, b := pairIdentities(*pair)
		for _, id := range []hanode.Node{a, b} {
			for _, x := range []netip.Addr{id.Management, id.Transit, id.Loopback, id.Link} {
				if x.IsValid() {
					add(x.String())
				}
			}
		}
	} else {
		add(h.MgmtAddress)
		if n.Transit != nil {
			add(n.Transit.Address)
		}
	}
	for _, p := range n.Prefixes() {
		add(p)
	}
	if b := core.EffectiveBGP(s); b != nil {
		for _, nb := range b.Neighbors {
			add(nb.UpdateSource)
			if pair == nil {
				add(PeerAddress(s, h, nb))
			}
		}
	}
	for _, b := range n.ExtraAddresses {
		add(b.Address)
	}
	if pair != nil {
		return out
	}
	for _, hi := range h.Interfaces {
		for _, a := range hi.Addresses {
			add(a)
		}
	}
	return out
}

// pairIdentities are a pair's two nodes as this node's identity gives
// them, node a first.
func pairIdentities(n hanode.Node) (a, b hanode.Node) {
	peer := hanode.Node{ID: n.Peer.ID, Hostname: n.Peer.Hostname, Management: n.Peer.Management, Transit: n.Peer.Transit,
		Loopback: n.Peer.Loopback, Link: n.Peer.Link}
	if n.ID == "b" {
		return peer, n
	}
	return n, peer
}

// DNSContentHash hashes a DNS manifest's content: generated_at, the
// revision and the SOA serials (the revision), the API nodes (their roles
// are status, and the peer is listed only once its record is verified) and
// the cluster are not content.
func DNSContentHash(m DNSManifest) string {
	m.GeneratedAt, m.Revision, m.APINodes, m.Cluster = "", 0, nil, nil
	zs := make([]DNSZone, len(m.Zones))
	for i, z := range m.Zones {
		z.SOA.Serial = 0
		zs[i] = z
	}
	m.Zones = zs
	b, _ := json.Marshal(m)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// DNSManifest returns the DNS manifest and its ETag (GET /link/dns), from
// the plan in force. The revision increases whenever the content changes.
func (s *Service) DNSManifest(ctx context.Context) (*DNSManifest, string, error) {
	plans, err := s.d.Core.Plans(ctx)
	if err != nil {
		return nil, "", err
	}
	in := DNSManifestInput{Site: plans.Draft, Version: s.d.Version, Build: core.CoreBuild, Now: s.now()}
	if plans.Applied != nil && plans.Deployed {
		in.Site, in.Deployed = *plans.Applied, true
	}
	if in.InstanceID, err = s.d.Store.InstanceID(ctx); err != nil {
		return nil, "", err
	}
	if in.Host, err = s.d.Core.HostFacts(ctx); err != nil {
		return nil, "", err
	}
	if s.d.Pair != nil {
		if pv := s.d.Pair(ctx); pv != nil {
			in.Pair = &pv.Node
		}
	}
	if s.d.APINodes != nil {
		in.APINodes = s.d.APINodes(ctx)
	}
	if in.Deployed {
		if in.IMS, err = s.imsDNSPublished(ctx); err != nil {
			return nil, "", err
		}
		if s.d.LiveNames != nil {
			in.Live = s.d.LiveNames(ctx)
		}
	}
	m := BuildDNSManifest(in)
	hash := DNSContentHash(m)
	rev, err := s.d.Store.BumpDNSManifest(ctx, hash)
	if err != nil {
		return nil, "", err
	}
	m.Revision = rev
	for i := range m.Zones {
		m.Zones[i].SOA.Serial = rev
	}
	s.dnsRevision(&m)
	m.Cluster = s.cluster(ctx)
	return &m, fmt.Sprintf("\"d%d-%s\"", rev, hash[:8]), nil
}

// CoreChanged wakes the DNS manifest's long polls: the core's plans were
// saved (a deployment, a rollback). The provisioner calls it.
func (s *Service) CoreChanged() {
	s.cmu.Lock()
	defer s.cmu.Unlock()
	if s.changed != nil {
		close(s.changed)
	}
	s.changed = make(chan struct{})
}

// coreChange is the channel the next CoreChanged closes.
func (s *Service) coreChange() <-chan struct{} {
	s.cmu.Lock()
	defer s.cmu.Unlock()
	if s.changed == nil {
		s.changed = make(chan struct{})
	}
	return s.changed
}

// MaxDNSWait is the longest long poll of GET /link/dns.
const MaxDNSWait = 60 * time.Second

// WaitDNSManifest is the DNS manifest, after waiting up to wait for it to
// differ from the one held (etag, the If-None-Match; "": the current one):
// it answers as soon as the revision changes, else when wait ends with the
// current manifest. The core's plans being saved wakes it at once; it also
// looks every DNSPoll (other inputs, such as the host's addresses).
func (s *Service) WaitDNSManifest(ctx context.Context, etag string, wait time.Duration) (*DNSManifest, string, error) {
	wait = min(max(wait, 0), MaxDNSWait)
	ch := s.coreChange()
	m, cur, err := s.DNSManifest(ctx)
	if err != nil || wait == 0 {
		return m, cur, err
	}
	held := strings.TrimPrefix(etag, "W/")
	if held == "" {
		held = cur
	}
	if cur != held {
		return m, cur, nil
	}
	end := time.NewTimer(wait)
	defer end.Stop()
	tick := time.NewTicker(s.d.DNSPoll)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return m, cur, nil
		case <-end.C:
			return m, cur, nil
		case <-ch:
			ch = s.coreChange()
		case <-tick.C:
		}
		nm, ne, err := s.DNSManifest(ctx)
		if err != nil {
			return nil, "", err
		}
		m, cur = nm, ne
		if cur != held {
			return m, cur, nil
		}
	}
}
