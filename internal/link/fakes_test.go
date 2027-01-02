package link

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/Easy5GCore/EasyOpen5GS/internal/auth"
	"github.com/Easy5GCore/EasyOpen5GS/internal/core"
	"github.com/Easy5GCore/EasyOpen5GS/internal/jobs"
	"github.com/Easy5GCore/EasyOpen5GS/internal/network"
	"github.com/Easy5GCore/EasyOpen5GS/internal/provision"
	"github.com/Easy5GCore/EasyOpen5GS/internal/subscribers"
)

// Documentation addresses only (RFC 5737).
func testHost() core.HostFacts {
	return core.HostFacts{
		Interfaces: []core.HostIf{
			{Name: "lo", Kind: "loopback", Addresses: []string{"127.0.0.1/8"}, Up: true},
			{Name: "ens18", Kind: "ethernet", MAC: "02:00:00:00:00:01", Addresses: []string{"198.51.100.20/24"}, Up: true},
			{Name: "ens19", Kind: "ethernet", MAC: "02:00:00:00:00:02", Up: true},
		},
		DefaultInterface: "ens18",
		MgmtAddress:      "198.51.100.20",
	}
}

func testSite() core.Site {
	h := testHost()
	s := core.Defaults(h)
	s.Identity.MCC, s.Identity.MNC = "001", "01"
	s.Network.Mode = core.ModeL3
	s.Network.L3.TransitAddress = "192.0.2.20/24"
	s.Network.L3.Block = "203.0.113.0/27"
	s.DNNs = []core.DNN{{Name: "internet", Subnet: "10.45.0.0/24", DNS: []string{"9.9.9.9"}, MTU: 1400, NAT: true}}
	core.Resolve(&s, h)
	return s
}

func testManifest(t *testing.T) IMSManifest {
	t.Helper()
	b, err := os.ReadFile("testdata/ims-manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	var m IMSManifest
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// fakeCore plans by diffing the target against the plan in force.
type fakeCore struct {
	mu       sync.Mutex
	applied  *core.Site
	draft    core.Site
	saved    bool
	risks    []provision.Risk
	running  uint64
	nextJob  uint64
	deploys  []provision.SiteDeploy
	restarts int
	jobs     *fakeJobs
	rebase   string
}

func (f *fakeCore) Plans(context.Context) (*provision.Plans, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p := &provision.Plans{Draft: f.draft.Clone(), DraftSaved: f.saved}
	if f.applied != nil {
		a := f.applied.Clone()
		p.Applied, p.Deployed = &a, true
	}
	return p, nil
}

func (f *fakeCore) HostFacts(context.Context) (core.HostFacts, error) { return testHost(), nil }

func hashSites(a *core.Site, b core.Site) string {
	ja, _ := json.Marshal(a)
	jb, _ := json.Marshal(b)
	h := sha256.Sum256(append(ja, jb...))
	return hex.EncodeToString(h[:8])
}

func (f *fakeCore) PlanSite(_ context.Context, s core.Site, _ network.Admin) (*provision.Preview, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	pv := &provision.Preview{Units: []provision.UnitAction{}, Problems: []core.Problem{}}
	if f.applied == nil || !sameSite(*f.applied, s) {
		pv.Units = append(pv.Units,
			provision.UnitAction{Unit: "open5gs-smfd.service", Action: provision.ActRestart, Reason: "smf.yaml changed"},
			provision.UnitAction{Unit: "open5gs-pcrfd.service", Action: provision.ActRestart, Reason: "pcrf.conf changed"},
			provision.UnitAction{Unit: "named.service", Action: provision.ActRestart, Reason: "zones changed"})
		pv.Files = []provision.PreviewFile{{Path: "/etc/open5gs/smf.yaml", Status: provision.StatusChanged}}
		pv.Network.Risks = append([]provision.Risk{}, f.risks...)
	}
	pv.Expect = hashSites(f.applied, s)
	return pv, nil
}

func (f *fakeCore) DeploySite(_ context.Context, d provision.SiteDeploy) (uint64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.running != 0 {
		return 0, provision.ErrBusy
	}
	if d.Expect != hashSites(f.applied, d.Site) {
		return 0, provision.ErrStale
	}
	f.nextJob++
	f.deploys = append(f.deploys, d)
	s := d.Site.Clone()
	f.applied = &s
	f.jobs.add(f.nextJob)
	return f.nextJob, nil
}

func (f *fakeCore) RebaseDraftIMS(context.Context, core.Site) (string, string, error) {
	if f.rebase == "" {
		return provision.RebaseNotNeeded, "", nil
	}
	return f.rebase, "", nil
}

func (f *fakeCore) RestartMobility(context.Context, uint64, string) (uint64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.running != 0 {
		return 0, provision.ErrBusy
	}
	f.restarts++
	f.nextJob++
	f.jobs.add(f.nextJob)
	return f.nextJob, nil
}

func (f *fakeCore) JobVersion(_ context.Context, job uint64) uint64 { return job + 100 }
func (f *fakeCore) Running() uint64                                 { return f.running }
func (f *fakeCore) NetworkPending(context.Context) (bool, error)    { return false, nil }

type fakeJobs struct {
	mu   sync.Mutex
	jobs map[uint64]*jobs.Job
}

func (j *fakeJobs) add(id uint64) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.jobs[id] = &jobs.Job{ID: id, Status: jobs.StatusRunning, Title: "job", Steps: []jobs.JobStep{}}
}

func (j *fakeJobs) finish(id uint64, status string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	now := time.Now()
	j.jobs[id].Status, j.jobs[id].FinishedAt = status, &now
}

func (j *fakeJobs) Get(_ context.Context, id uint64) (*jobs.Job, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	x, ok := j.jobs[id]
	if !ok {
		return nil, errors.New("no job")
	}
	c := *x
	return &c, nil
}

type fakePrincipals struct {
	mu       sync.Mutex
	accounts []auth.ServiceAccount
	tokens   map[uint64]*fakeToken
	next     uint64
}

type fakeToken struct {
	user    uint64
	opts    auth.TokenOptions
	revoked bool
	expires time.Time
}

func (p *fakePrincipals) CreateServiceAccount(_ context.Context, name, desc string, roles []string) (uint64, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.next++
	p.accounts = append(p.accounts, auth.ServiceAccount{ID: p.next, Name: name, Description: desc, Roles: roles})
	return p.next, nil
}

func (p *fakePrincipals) ServiceAccounts(context.Context) ([]auth.ServiceAccount, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := []auth.ServiceAccount{}
	for _, a := range p.accounts {
		a.Tokens = nil
		for id, t := range p.tokens {
			if t.user == a.ID {
				a.Tokens = append(a.Tokens, auth.APIToken{ID: id, Revoked: t.revoked})
			}
		}
		out = append(out, a)
	}
	return out, nil
}

func (p *fakePrincipals) CreateToken(_ context.Context, user uint64, _ string, o auth.TokenOptions) (*auth.CreatedToken, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.next++
	if p.tokens == nil {
		p.tokens = map[uint64]*fakeToken{}
	}
	p.tokens[p.next] = &fakeToken{user: user, opts: o}
	pfx := fmt.Sprintf("%08x", p.next)
	return &auth.CreatedToken{ID: p.next, Token: "eo5g_" + pfx + "_secret", Prefix: pfx}, nil
}

func (p *fakePrincipals) RevokeAPIToken(_ context.Context, id, _ uint64) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if t, ok := p.tokens[id]; ok {
		t.revoked = true
	}
	return nil
}

func (p *fakePrincipals) SetTokenSources(_ context.Context, id uint64, src []string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.tokens[id].opts.AllowedSources = src
	return nil
}

func (p *fakePrincipals) SetTokenExpiry(_ context.Context, id uint64, at time.Time) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.tokens[id].expires = at
	return nil
}

func (p *fakePrincipals) DisableServiceAccount(_ context.Context, id uint64) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	for i := range p.accounts {
		if p.accounts[i].ID == id {
			p.accounts[i].Disabled = true
		}
	}
	for _, t := range p.tokens {
		if t.user == id {
			t.revoked = true
		}
	}
	return nil
}

func (p *fakePrincipals) EnableServiceAccount(_ context.Context, id uint64) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	for i := range p.accounts {
		if p.accounts[i].ID == id {
			p.accounts[i].Disabled = false
		}
	}
	return nil
}

type fakeSubs struct {
	mu   sync.Mutex
	dnns map[string][]string
	keys map[string]subscribers.SubscriberKeys
	// imeisv is the IMEISV the core stored per IMSI.
	imeisv map[string]string
}

func (f *fakeSubs) EnsureIMSAccess(_ context.Context, imsi string, o subscribers.IMSAccessOptions) subscribers.IMSAccessResult {
	f.mu.Lock()
	defer f.mu.Unlock()
	have, ok := f.dnns[imsi]
	if !ok {
		return subscribers.IMSAccessResult{IMSI: imsi, Result: subscribers.IMSAccessFailed, DNNsAdded: []string{}, Detail: "no such subscriber"}
	}
	added := []string{}
	for _, d := range o.DNNs {
		found := false
		for _, h := range have {
			found = found || h == d
		}
		if !found {
			have = append(have, d)
			added = append(added, d)
		}
	}
	f.dnns[imsi] = have
	if len(added) == 0 {
		return subscribers.IMSAccessResult{IMSI: imsi, Result: subscribers.IMSAccessAlready, DNNsAdded: added}
	}
	return subscribers.IMSAccessResult{IMSI: imsi, Result: subscribers.IMSAccessAdded, DNNsAdded: added}
}

func (f *fakeSubs) List(_ context.Context, _ subscribers.ListFilter, offset, limit int) ([]subscribers.SubscriberSummary, int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var all []subscribers.SubscriberSummary
	for _, imsi := range sortedKeys(f.dnns) {
		all = append(all, subscribers.SubscriberSummary{IMSI: imsi, MSISDN: []string{"1555" + imsi[len(imsi)-7:]}, DNNs: f.dnns[imsi], IMEISV: f.imeisv[imsi]})
	}
	end := min(offset+limit, len(all))
	if offset > len(all) {
		offset = len(all)
	}
	return all[offset:end], len(all), nil
}

func (f *fakeSubs) Keys(_ context.Context, imsi string) (*subscribers.SubscriberKeys, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	k, ok := f.keys[imsi]
	if !ok {
		return nil, errors.New("subscriber not found")
	}
	return &k, nil
}

func sortedKeys(m map[string][]string) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	for i := range out {
		for j := i + 1; j < len(out); j++ {
			if out[j] < out[i] {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
}

type nopSealer struct{}

func (nopSealer) Seal(_ string, b []byte) ([]byte, error) { return append([]byte("s:"), b...), nil }
func (nopSealer) Open(_ string, b []byte) ([]byte, error) { return b[2:], nil }

func testCA(t *testing.T) []byte {
	t.Helper()
	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test CA"}, NotBefore: time.Now(),
		NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &k.PublicKey, k)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

type rig struct {
	svc   *Service
	core  *fakeCore
	jobs  *fakeJobs
	pr    *fakePrincipals
	subs  *fakeSubs
	store *MemStore
	now   time.Time
}

func newRig(t *testing.T) *rig {
	t.Helper()
	s := testSite()
	fj := &fakeJobs{jobs: map[uint64]*jobs.Job{}}
	fc := &fakeCore{applied: &s, draft: s.Clone(), jobs: fj}
	r := &rig{core: fc, jobs: fj, pr: &fakePrincipals{}, store: NewMemStore(), now: time.Date(2026, 12, 17, 8, 0, 0, 0, time.UTC),
		subs: &fakeSubs{dnns: map[string][]string{"001010000000001": {"internet"}, "001010000000002": {"internet", "ims"}},
			keys: map[string]subscribers.SubscriberKeys{"001010000000001": {K: "00112233445566778899AABBCCDDEEFF", OPc: "FFEEDDCCBBAA99887766554433221100", AMF: "8000"}}}}
	ca := testCA(t)
	r.svc = New(Deps{Store: r.store, Core: fc, Jobs: fj, Principals: r.pr, Sealer: nopSealer{}, Subs: r.subs, Version: "test",
		CAPEM: func() ([]byte, error) { return ca, nil }, Now: func() time.Time { return r.now }, Poll: time.Hour})
	return r
}

// pair mints a code and pairs from src.
func (r *rig) pair(t *testing.T, src string, m *IMSManifest) *PairResult {
	t.Helper()
	ctx := context.Background()
	mint, err := r.svc.Mint(ctx, MintRequest{}, "core.example.net:8443", "admin")
	if err != nil {
		t.Fatal(err)
	}
	res, err := r.svc.Pair(ctx, PairRequest{Code: mint.Code, Peer: Peer{Kind: "easyims", InstanceID: "2b7f1e0a-58e4-4f0f-8a5e-0d4b1f6c9e77",
		Name: "ims.example.net", LinkAPI: []int{1}}, IMSManifest: m}, src)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func (r *rig) link(t *testing.T) *Link {
	t.Helper()
	l, err := r.store.ActiveLink(context.Background(), PeerEasyIMS)
	if err != nil {
		t.Fatal(err)
	}
	return l
}
