package link

// The IMS zones on EasyDNS: EasyIMS publishes the records of the IMS zones
// it serves (PUT /link/ims/dns, schema easyims.dns/v1); the core stores
// them and, while it owns EasyDNS, serves them to it in the DNS manifest
// (GET /link/dns, purpose ims, rule ims.zone) in place of the delegation
// to EasyIMS's DNS. EasyIMS then hands its own DNS over to EasyDNS: its
// BIND becomes a forward-only cache like the core's.

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/Easy5GCore/EasyOpen5GS/internal/core"
)

// IMSDNSSchema is the schema of EasyIMS's publication.
const IMSDNSSchema = "easyims.dns/v1"

// Limits of a publication.
const (
	maxIMSZones   = 8
	maxIMSRecords = 2000
)

// imsRecordTypes are the record types a publication may hold (the zone's
// SOA and NS are the core's: EasyDNS is their name server).
var imsRecordTypes = []string{"A", "AAAA", "CNAME", "SRV", "NAPTR", "TXT", "MX", "PTR"}

// IMSDNSRecord is one record of a published zone.
type IMSDNSRecord struct {
	Name   string `json:"name" maxLength:"253" example:"pcscf.ims.mnc001.mcc001.3gppnetwork.org." doc:"The owner, absolute (trailing dot), inside the zone"`
	Type   string `json:"type" enum:"A,AAAA,CNAME,SRV,NAPTR,TXT,MX,PTR" example:"A"`
	TTL    int    `json:"ttl" minimum:"0" maximum:"86400" example:"300" doc:"Seconds; 0: the zone's TTL"`
	Rdata  string `json:"rdata" minLength:"1" maxLength:"512" example:"192.0.2.71" doc:"Presentation form; names inside it absolute"`
	Reason string `json:"reason,omitempty" required:"false" maxLength:"200" doc:"Why EasyIMS publishes it, in words"`
}

// IMSDNSZone is one published zone.
type IMSDNSZone struct {
	Name    string         `json:"name" maxLength:"253" example:"ims.mnc001.mcc001.3gppnetwork.org" doc:"The zone (no trailing dot): the IMS domain, the IMS home domain of one of the core's Additional PLMNs with IMS on (ims.mnc<MNC>.mcc<MCC>.3gppnetwork.org), or one under them"`
	TTL     int            `json:"ttl" minimum:"0" maximum:"86400" example:"300"`
	Records []IMSDNSRecord `json:"records" maxItems:"2000"`
}

// IMSDNSDoc is the body of PUT /link/ims/dns.
type IMSDNSDoc struct {
	Schema string       `json:"schema" example:"easyims.dns/v1"`
	Mode   string       `json:"mode" enum:"local,easydns" doc:"EasyIMS's own DNS: local (its BIND serves the zones) or easydns (handed over)"`
	Zones  []IMSDNSZone `json:"zones" maxItems:"8"`
}

// IMSDNSResult answers PUT /link/ims/dns.
type IMSDNSResult struct {
	Stored    bool     `json:"stored" doc:"The core stored the publication"`
	ETag      string   `json:"etag" doc:"The stored publication's entity tag"`
	CoreMode  string   `json:"core_mode" enum:"local,easydns" doc:"The core's own DNS mode (dns.mode)"`
	Published bool     `json:"published" doc:"The core serves the zones to EasyDNS now (it owns EasyDNS)"`
	Records   int      `json:"records" doc:"Records stored"`
	Notes     []string `json:"notes" doc:"What the core noted"`
}

// IMSDNSStored answers GET /link/ims/dns.
type IMSDNSStored struct {
	Stored    bool       `json:"stored"`
	Doc       *IMSDNSDoc `json:"doc,omitempty" required:"false" doc:"The last publication (absent: none)"`
	ETag      string     `json:"etag"`
	StoredAt  *time.Time `json:"stored_at,omitempty" required:"false"`
	CoreMode  string     `json:"core_mode" enum:"local,easydns"`
	Published bool       `json:"published"`
}

// imsDNSRec is what the store keeps.
type imsDNSRec struct {
	Doc      IMSDNSDoc `json:"doc"`
	ETag     string    `json:"etag"`
	StoredAt time.Time `json:"stored_at"`
	LinkID   string    `json:"link_id"`
}

// EasyDNSInfo is the EasyDNS pair this core owns, for EasyIMS.
type EasyDNSInfo struct {
	Owned     bool     `json:"owned" doc:"This core owns an EasyDNS server or pair (adopted, not released)"`
	Servers   []string `json:"servers" doc:"The name servers' addresses: ns1 (node a's loopback), ns2 (node b's)"`
	Names     []string `json:"names" doc:"The name servers' names (ns1.<zone>., ns2.<zone>.)"`
	Auth      string   `json:"auth" doc:"The floating authoritative address"`
	Recursive string   `json:"recursive" doc:"The floating recursive address"`
	IMSZones  bool     `json:"ims_zones" doc:"The core serves the IMS zones EasyIMS published through EasyDNS"`
}

// SetEasyDNS wires what the core knows of the EasyDNS it owns (nil result:
// none). The API sets it once the EasyDNS service exists.
func (s *Service) SetEasyDNS(f func(ctx context.Context) *EasyDNSInfo) { s.easydns = f }

// ownedEasyDNS is the EasyDNS this core owns, nil when none.
func (s *Service) ownedEasyDNS(ctx context.Context) *EasyDNSInfo {
	if s.easydns == nil {
		return nil
	}
	if e := s.easydns(ctx); e != nil && e.Owned {
		return e
	}
	return nil
}

// IMSDNSZoneSet are the zones EasyIMS may publish: the IMS domain and the
// ims subdomain of every PLMN parent zone, then the IMS home domains of the
// additional PLMNs with IMS on (EasyIMS's additional home domains), and
// zones under them.
func IMSDNSZoneSet(s core.Site) []string {
	out := []string{}
	add := func(z string) {
		z = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(z), "."))
		if z != "" && !slices.Contains(out, z) {
			out = append(out, z)
		}
	}
	add(core.ZoneIMS(s))
	for _, p := range core.ParentZones(s) {
		add("ims." + p)
	}
	for _, z := range core.ExtraIMSZones(s) {
		add(z)
	}
	return out
}

func imsZoneAllowed(s core.Site, z string) bool {
	for _, a := range IMSDNSZoneSet(s) {
		if z == a || strings.HasSuffix(z, "."+a) {
			return true
		}
	}
	return false
}

// validIMSDNS checks a publication against the plan in force and returns
// it in canonical form (names lower case, zones without the dot).
func validIMSDNS(s core.Site, d IMSDNSDoc) (IMSDNSDoc, int, error) {
	if d.Schema != IMSDNSSchema {
		return d, 0, errf(422, "link.schema_unsupported", "schema %q: this core takes %s", d.Schema, IMSDNSSchema)
	}
	if d.Mode != "local" && d.Mode != "easydns" {
		return d, 0, errf(422, "link.invalid", "mode %q: local or easydns", d.Mode)
	}
	if len(d.Zones) > maxIMSZones {
		return d, 0, errf(422, "link.invalid", "%d zones: at most %d", len(d.Zones), maxIMSZones)
	}
	own := map[string]bool{}
	for _, z := range core.DNSZones(s) {
		own[z.Name] = true
	}
	out := IMSDNSDoc{Schema: d.Schema, Mode: d.Mode, Zones: []IMSDNSZone{}}
	n := 0
	var errs []FieldError
	bad := func(path, format string, a ...any) {
		errs = append(errs, FieldError{Location: path, Message: fmt.Sprintf(format, a...)})
	}
	for i, z := range d.Zones {
		zn := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(z.Name), "."))
		if !imsZoneAllowed(s, zn) || own[zn] {
			return d, 0, errf(422, "link.dns_zone_foreign", "zone %q is not an IMS zone of this core (%s): the core serves its own zones itself, and takes the IMS zone of another PLMN only once that PLMN is one of its Additional PLMNs with IMS on (Core setup → Identity → Additional PLMNs: turn IMS on for the PLMN)",
				z.Name, strings.Join(IMSDNSZoneSet(s), ", "))
		}
		if slices.ContainsFunc(out.Zones, func(o IMSDNSZone) bool { return o.Name == zn }) {
			bad(fmt.Sprintf("zones[%d].name", i), "zone %s is listed twice", zn)
			continue
		}
		oz := IMSDNSZone{Name: zn, TTL: z.TTL, Records: []IMSDNSRecord{}}
		for j, r := range z.Records {
			path := fmt.Sprintf("zones[%d].records[%d]", i, j)
			name := strings.ToLower(strings.TrimSpace(r.Name))
			typ := strings.ToUpper(strings.TrimSpace(r.Type))
			data := strings.Join(strings.Fields(r.Rdata), " ")
			switch {
			case !strings.HasSuffix(name, ".") || (name != zn+"." && !strings.HasSuffix(name, "."+zn+".")):
				bad(path+".name", "%q is not an absolute name inside %s", r.Name, zn)
				continue
			case !slices.Contains(imsRecordTypes, typ):
				bad(path+".type", "type %q: one of %s (the zone's SOA and NS are EasyDNS's)", r.Type, strings.Join(imsRecordTypes, ", "))
				continue
			case data == "" || strings.ContainsAny(data, "\n;"):
				bad(path+".rdata", "rdata %q", r.Rdata)
				continue
			case r.TTL < 0 || r.TTL > 86400:
				bad(path+".ttl", "ttl %d: 0 to 86400", r.TTL)
				continue
			}
			if typ == "A" || typ == "AAAA" {
				ip, err := netip.ParseAddr(data)
				if err != nil || (typ == "A") != ip.Is4() {
					bad(path+".rdata", "%q is not an IPv%s address", r.Rdata, map[bool]string{true: "4", false: "6"}[typ == "A"])
					continue
				}
				data = ip.String()
			}
			oz.Records = append(oz.Records, IMSDNSRecord{Name: name, Type: typ, TTL: r.TTL, Rdata: data, Reason: strings.TrimSpace(r.Reason)})
			n++
		}
		out.Zones = append(out.Zones, oz)
	}
	if n > maxIMSRecords {
		return d, 0, errf(422, "link.invalid", "%d records: at most %d", n, maxIMSRecords)
	}
	if len(errs) > 0 {
		e := errf(422, "link.invalid", "the publication has %d invalid entries", len(errs))
		e.Errors = errs
		return d, 0, e
	}
	return out, n, nil
}

func imsDNSETag(d IMSDNSDoc) string {
	b, _ := json.Marshal(d)
	h := sha256.Sum256(b)
	return fmt.Sprintf("\"i-%s\"", hex.EncodeToString(h[:])[:16])
}

// imsDNSPublished is the stored publication the DNS manifest serves: only
// while EasyIMS is linked and the core owns EasyDNS.
func (s *Service) imsDNSPublished(ctx context.Context) (*IMSDNSDoc, error) {
	if s.ownedEasyDNS(ctx) == nil {
		return nil, nil
	}
	l, err := s.active(ctx, PeerEasyIMS)
	if err != nil || l == nil {
		return nil, err
	}
	rec, err := s.loadIMSDNS(ctx)
	if err != nil || rec == nil || rec.LinkID != l.ID {
		return nil, err
	}
	return &rec.Doc, nil
}

// PutIMSDNS stores EasyIMS's publication (PUT /link/ims/dns).
func (s *Service) PutIMSDNS(ctx context.Context, l *Link, d IMSDNSDoc) (*IMSDNSResult, error) {
	plans, err := s.d.Core.Plans(ctx)
	if err != nil {
		return nil, err
	}
	if plans.Applied == nil || !plans.Deployed {
		return nil, errf(409, "link.core_not_deployed", "the core plan is not deployed: it has no zones to place the IMS zones under")
	}
	site := plans.Applied.Clone()
	core.Normalize(&site)
	doc, n, err := validIMSDNS(site, d)
	if err != nil {
		return nil, err
	}
	rec := imsDNSRec{Doc: doc, ETag: imsDNSETag(doc), StoredAt: s.now().UTC(), LinkID: l.ID}
	prev, err := s.loadIMSDNS(ctx)
	if err != nil {
		return nil, err
	}
	if prev == nil || prev.ETag != rec.ETag || prev.LinkID != rec.LinkID {
		if err := s.saveIMSDNS(ctx, rec); err != nil {
			return nil, err
		}
		s.CoreChanged() // the DNS manifest's long polls
	}
	res := &IMSDNSResult{Stored: true, ETag: rec.ETag, CoreMode: core.DNSMode(site), Records: n, Notes: []string{}}
	if e := s.ownedEasyDNS(ctx); e != nil {
		res.Published = true
		res.Notes = append(res.Notes, fmt.Sprintf("EasyDNS (%s) serves the %d zone(s) from the next DNS manifest on", strings.Join(e.Servers, ", "), len(doc.Zones)))
	} else {
		res.Notes = append(res.Notes, "The core owns no EasyDNS: the publication is kept and served once it does")
	}
	if !core.EasyDNSMode(site) {
		res.Notes = append(res.Notes, "The core's own DNS is local: hand it over to EasyDNS (the core's DNS page) before EasyIMS hands over its own")
	}
	if s.d.Audit != nil {
		s.d.Audit(ctx, "link.ims_dns", "link:"+l.ID, map[string]any{"zones": len(doc.Zones), "records": n, "mode": doc.Mode}, nil)
	}
	return res, nil
}

// IMSDNS is the stored publication (GET /link/ims/dns).
func (s *Service) IMSDNS(ctx context.Context) (*IMSDNSStored, error) {
	out := &IMSDNSStored{CoreMode: core.DNSModeLocal}
	if plans, err := s.d.Core.Plans(ctx); err == nil && plans.Applied != nil {
		out.CoreMode = core.DNSMode(*plans.Applied)
	}
	rec, err := s.loadIMSDNS(ctx)
	if err != nil || rec == nil {
		return out, err
	}
	t := rec.StoredAt
	out.Stored, out.Doc, out.ETag, out.StoredAt = true, &rec.Doc, rec.ETag, &t
	pub, err := s.imsDNSPublished(ctx)
	out.Published = err == nil && pub != nil
	return out, nil
}

// ---------------------------------------------------------------- store

const imsDNSSetting = "link.ims_dns"

func (s *Service) loadIMSDNS(ctx context.Context) (*imsDNSRec, error) {
	raw, ok, err := s.d.Store.Setting(ctx, imsDNSSetting)
	if err != nil || !ok {
		return nil, err
	}
	var r imsDNSRec
	if err := json.Unmarshal([]byte(raw), &r); err != nil {
		return nil, fmt.Errorf("the stored IMS publication: %w", err)
	}
	return &r, nil
}

func (s *Service) saveIMSDNS(ctx context.Context, r imsDNSRec) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return s.d.Store.PutSetting(ctx, imsDNSSetting, string(b))
}

// Setting implements Store (app_settings).
func (s SQLStore) Setting(ctx context.Context, name string) (string, bool, error) {
	var raw string
	err := s.DB.QueryRowContext(ctx, `SELECT value FROM app_settings WHERE name = ?`, name).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return raw, err == nil, err
}

// PutSetting implements Store.
func (s SQLStore) PutSetting(ctx context.Context, name, value string) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO app_settings (name, value) VALUES (?, ?)
		ON DUPLICATE KEY UPDATE value = VALUES(value)`, name, value)
	return err
}

// Setting implements Store.
func (m *MemStore) Setting(_ context.Context, name string) (string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	v, ok := m.settings[name]
	return v, ok, nil
}

// PutSetting implements Store.
func (m *MemStore) PutSetting(_ context.Context, name, value string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.settings == nil {
		m.settings = map[string]string{}
	}
	m.settings[name] = value
	return nil
}

// ---------------------------------------------------------------- the DNS manifest

// withIMSZones puts the published IMS zones into a DNS manifest: each zone
// with EasyDNS as its name server (the loopback glue EasyDNS rewrites to
// its authoritative address, as for the core's own zones), and the PLMN
// parents' ims delegation pointed at the same name server instead of
// EasyIMS's DNS.
func withIMSZones(m *DNSManifest, d *IMSDNSDoc) {
	if d == nil || len(d.Zones) == 0 {
		return
	}
	for i, z := range m.Zones {
		var recs []DNSRR
		for _, r := range z.Records {
			if r.Rule == "ims.delegation" && r.Type == "A" {
				r.RData, r.Scope = "127.0.0.1", "host-local"
				r.Reason = "Glue of the ims subdomain's name server: EasyDNS serves the zone from EasyIMS's records"
			} else if r.Rule == "ims.delegation" {
				r.Reason = "The ims subdomain: EasyDNS serves it from the records EasyIMS published"
			}
			recs = append(recs, r)
		}
		m.Zones[i].Records = recs
	}
	m.DNS.Delegations = []Delegation{}
	for _, z := range d.Zones {
		ttl := z.TTL
		if ttl <= 0 {
			ttl = 300
		}
		dz := DNSZone{Name: z.Name, Purpose: "ims", TTL: ttl,
			SOA: DNSSOA{MName: "ns." + z.Name + ".", RName: "hostmaster." + z.Name + ".", Refresh: 3600, Retry: 900, Expire: 604800,
				Minimum: 300, Serial: m.Revision},
			Records: []DNSRR{
				{Name: z.Name + ".", Type: "NS", TTL: ttl, RData: "ns." + z.Name + ".", Rule: "zone.ns", Reason: "The zone's name server: EasyDNS", Scope: "global"},
				{Name: "ns." + z.Name + ".", Type: "A", TTL: ttl, RData: "127.0.0.1", Rule: "zone.ns", Reason: "Glue of the zone's name server (EasyDNS's authoritative address there)", Scope: "host-local"},
			}}
		for _, r := range z.Records {
			rt := r.TTL
			if rt <= 0 {
				rt = ttl
			}
			reason := r.Reason
			if reason == "" {
				reason = "A record EasyIMS published"
			}
			dz.Records = append(dz.Records, DNSRR{Name: r.Name, Type: r.Type, TTL: rt, RData: r.Rdata, Rule: "ims.zone", Reason: reason, Scope: "global"})
		}
		m.Zones = append(m.Zones, dz)
	}
}

// withLiveNames puts the names the hand-edited NF files need into a DNS
// manifest (rule nf.hand-edit): a generated record of the name takes the
// file's address, any other name joins the zone that holds it, or a zone of
// its own (EasyDNS as its name server).
func withLiveNames(m *DNSManifest, live []core.LiveName) {
	for _, l := range live {
		ip, err := netip.ParseAddr(l.Address)
		if err != nil {
			continue
		}
		typ, scope := "A", "global"
		if ip.Is6() && !ip.Is4In6() {
			typ = "AAAA"
		}
		if ip.IsLoopback() {
			scope = "host-local"
		}
		fq := l.Name + "."
		zi := -1
		for i, z := range m.Zones {
			if (l.Name == z.Name || strings.HasSuffix(l.Name, "."+z.Name)) && (zi < 0 || len(z.Name) > len(m.Zones[zi].Name)) {
				zi = i
			}
		}
		if zi < 0 {
			m.Zones = append(m.Zones, DNSZone{Name: l.Name, Purpose: "local", TTL: 300,
				SOA: DNSSOA{MName: "ns." + fq, RName: "hostmaster." + fq, Refresh: 3600, Retry: 900, Expire: 604800, Minimum: 300},
				Records: []DNSRR{
					{Name: fq, Type: "NS", TTL: 300, RData: "ns." + fq, Rule: "zone.ns", Reason: "The zone's name server: EasyDNS", Scope: "global"},
					{Name: "ns." + fq, Type: "A", TTL: 300, RData: "127.0.0.1", Rule: "zone.ns", Reason: "Glue of the zone's name server (EasyDNS's authoritative address there)", Scope: "host-local"},
				}})
			zi = len(m.Zones) - 1
		}
		z := &m.Zones[zi]
		done := false
		for k, r := range z.Records {
			if r.Name == fq && r.Type == typ && r.Rule != "zone.ns" {
				z.Records[k].RData, z.Records[k].Rule, z.Records[k].Reason, z.Records[k].Scope = ip.String(), "nf.hand-edit", l.Reason, scope
				done = true
			}
		}
		if !done {
			z.Records = append(z.Records, DNSRR{Name: fq, Type: typ, TTL: z.TTL, RData: ip.String(), Rule: "nf.hand-edit", Reason: l.Reason, Scope: scope})
		}
	}
}

// ---------------------------------------------------------------- changes

// ChangedRecord is a record a new DNS manifest revision adds or changes.
type ChangedRecord struct {
	Name, Type, RData string
}

// ChangedRecords are the records of cur that prev lacks (added, or with
// new data), global scope only (EasyDNS answers host-local records to this
// core alone), each name and type once.
func ChangedRecords(prev, cur *DNSManifest) []ChangedRecord {
	if prev == nil || cur == nil {
		return nil
	}
	had := map[string]bool{}
	for _, z := range prev.Zones {
		for _, r := range z.Records {
			had[r.Name+"|"+r.Type+"|"+r.RData] = true
		}
	}
	var out []ChangedRecord
	seen := map[string]bool{}
	for _, z := range cur.Zones {
		for _, r := range z.Records {
			k := r.Name + "|" + r.Type
			if had[k+"|"+r.RData] || seen[k] || r.Rule == "zone.ns" || r.Scope == "host-local" {
				continue
			}
			seen[k] = true
			out = append(out, ChangedRecord{Name: strings.TrimSuffix(r.Name, "."), Type: r.Type, RData: r.RData})
		}
	}
	return out
}

// SetOnDNSRevision sets what runs when the DNS manifest gets a new revision
// on this node (in its own goroutine): the check that EasyDNS follows.
func (s *Service) SetOnDNSRevision(f func(ctx context.Context, rev int64, changed []ChangedRecord)) {
	s.dmu.Lock()
	defer s.dmu.Unlock()
	s.onDNS = f
}

// dnsRevision records the manifest just built and, when its revision is new
// on this node, runs the hook with what changed.
func (s *Service) dnsRevision(m *DNSManifest) {
	s.dmu.Lock()
	prev, f := s.lastDNS, s.onDNS
	cp := *m
	s.lastDNS = &cp
	s.dmu.Unlock()
	if f == nil || prev == nil || prev.Revision == m.Revision {
		return
	}
	ch := ChangedRecords(prev, &cp)
	go f(context.Background(), cp.Revision, ch)
}
