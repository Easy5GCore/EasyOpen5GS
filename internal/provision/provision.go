// Package provision deploys the core plan (internal/core) on this host: it
// keeps the draft and the plan in force, previews what a deployment changes
// (Open5GS files, services, the host network), runs the deployment as a job
// with compensation, and records every deployed plan as a version that can
// be rolled back to (a redeploy).
//
// The plan lives in app_settings under "core.site". The OSPF MD5 key never
// does: it is kept in the secret store (core.l3.auth_key) and handed to the
// network module, which keeps its own copy for FRR.
package provision

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/Easy5GCore/EasyOpen5GS/internal/agentapi"
	"github.com/Easy5GCore/EasyOpen5GS/internal/audit"
	"github.com/Easy5GCore/EasyOpen5GS/internal/configengine"
	"github.com/Easy5GCore/EasyOpen5GS/internal/core"
	"github.com/Easy5GCore/EasyOpen5GS/internal/jobs"
	"github.com/Easy5GCore/EasyOpen5GS/internal/network"
	"github.com/Easy5GCore/EasyOpen5GS/internal/secretstore"
)

// settingName is the app_settings row holding the plan.
const settingName = "core.site"

// authKeySecret is the secret-store name of the OSPF MD5 key.
const authKeySecret = "core.l3.auth_key"

// Job kinds and version sources.
const (
	JobDeploy      = "core.deploy"
	JobRollback    = "core.rollback"
	SourceDeploy   = "core_deploy"
	SourceRollback = "rollback"
)

// Agent is the part of the agent the provisioner reads through directly
// (outside jobs).
type Agent interface {
	ReadFile(ctx context.Context, path string) (*agentapi.FileInfo, error)
	StatFiles(ctx context.Context, paths []string) ([]agentapi.FileInfo, error)
	Units(ctx context.Context, names []string) ([]agentapi.UnitStatus, error)
	Prerequisites(ctx context.Context) ([]agentapi.Prerequisite, error)
	NetState(ctx context.Context) (*agentapi.NetState, error)
	Listeners(ctx context.Context, units []string) ([]agentapi.UnitListeners, error)
	DiameterCert(ctx context.Context, nf, identity string) (*agentapi.DiameterCertResponse, error)
	TunSync(ctx context.Context, multiQueue, dryRun bool) (*agentapi.TunSyncResponse, error)
}

// Network is the part of the network service a deployment uses.
type Network interface {
	Current(ctx context.Context) (network.Model, error)
	Preview(ctx context.Context, m network.Model, admin network.Admin) (*network.Preview, error)
	Apply(ctx context.Context, req network.ApplyRequest) (*network.Tx, *network.Preview, error)
	Confirm(ctx context.Context, id string, actor audit.Actor) (*network.Tx, error)
	Revert(ctx context.Context, id string, actor audit.Actor) (*network.Tx, error)
	Transactions(ctx context.Context) ([]network.Tx, error)
	PendingChange(ctx context.Context) (string, error)
	RefreshFirewall(ctx context.Context, actor audit.Actor) (bool, error)
}

// Engine is the part of the configuration engine a deployment uses: the
// files it writes are recorded in their components' history.
type Engine interface {
	Reserve(names ...string) (func(), error)
	LastBase(ctx context.Context, component, path string) (string, bool, error)
	RecordWrite(ctx context.Context, component, path, content, rawSHA, source, author string, authorID uint64, reason string) error
}

// Provisioner deploys the core plan.
type Provisioner struct {
	db *sql.DB
	// fileBases records what deployments wrote to files without a component.
	fileBases fileBaseStore
	// pair reads what the active node of an HA pair recorded of each
	// managed file (the standby rendering).
	pair    pairSource
	agent   Agent
	traced  jobs.AgentClient
	secrets *secretstore.Store
	jobs    *jobs.Runner
	audit   *audit.Logger
	engine  Engine
	net     Network
	log     *slog.Logger
	// stateDir holds open5gs-version (written by install.sh).
	stateDir string
	// mgmtAddr is the address the web UI listens on.
	mgmtAddr string

	mu sync.Mutex
	// running is the deployment job in progress (0: none).
	running uint64
	// settle is how long the services must stay up (tests shorten it).
	settle time.Duration
	// imsOwner says who owns site.ims ("", "local", "link:<id>"; link.go).
	imsOwner func(ctx context.Context) string
	// onSave runs after the plans are saved (SetOnSave).
	onSave func()
	// live caches the names hand edits of the NF files need (LiveNames).
	live liveNamesCache
}

// SetOnSave installs what runs after every save of the core's plans (a
// deployment, a rollback, a draft): the link wakes the DNS manifest's long
// polls with it.
func (p *Provisioner) SetOnSave(fn func()) { p.onSave = fn }

// Options configure a Provisioner.
type Options struct {
	DB       *sql.DB
	Agent    Agent
	Traced   jobs.AgentClient
	Secrets  *secretstore.Store
	Jobs     *jobs.Runner
	Audit    *audit.Logger
	Engine   Engine
	Network  Network
	Log      *slog.Logger
	StateDir string
	// Listen is the web UI's listen address (host:port).
	Listen string
}

// New returns a provisioner.
func New(o Options) *Provisioner {
	// The source build's stamp names its paths; without one the Open5GS
	// packages' apply.
	if b, err := os.ReadFile(core.BuildStampPath); err == nil {
		core.Build = core.ParseBuildStamp(string(b))
		core.CoreBuild = core.ParseBuildInfo(string(b))
	} else if v, err := os.ReadFile(filepath.Join(o.StateDir, "open5gs-version")); err == nil {
		core.CoreBuild = core.PackageBuildInfo(strings.TrimSpace(string(v)))
	}
	host := o.Listen
	if h, _, err := net.SplitHostPort(o.Listen); err == nil {
		host = h
	}
	if o.Log == nil {
		o.Log = slog.Default()
	}
	pr := &Provisioner{db: o.DB, agent: o.Agent, traced: o.Traced, secrets: o.Secrets, jobs: o.Jobs, audit: o.Audit,
		engine: o.Engine, net: o.Network, log: o.Log, stateDir: o.StateDir, mgmtAddr: host, settle: 15 * time.Second}
	if o.DB != nil {
		pr.fileBases = sqlFileBases{o.DB}
		src := dbPairSource{history: historyOf(o.DB), bases: pr.fileBases}
		if o.Secrets != nil {
			src.secrets = o.Secrets
		}
		pr.pair = src
	}
	return pr
}

// stored is the app_settings row.
type stored struct {
	Site       core.Site  `json:"site"`
	Applied    *core.Site `json:"applied,omitempty"`
	Deployed   bool       `json:"deployed"`
	DeployedAt *time.Time `json:"deployed_at,omitempty"`
	// Saved is false until a draft was saved (the defaults are shown then).
	Saved bool `json:"saved"`
	// Owned is what deployments added to the host network model.
	Owned NetOwned `json:"net_owned"`
	// FollowNotes are the draft values a hand edit of the SGW-U or UPF file
	// replaced (perf.go); the review says so until the draft is saved again
	// or deployed.
	FollowNotes []FollowNote `json:"follow_notes,omitempty"`
}

// FollowNote is one draft value the plan's following of a file replaced.
type FollowNote struct {
	Field   string `json:"field"`
	Message string `json:"message"`
}

// load reads the row; ok is false when nothing was ever saved.
func (p *Provisioner) load(ctx context.Context) (stored, bool, error) {
	var raw string
	err := p.db.QueryRowContext(ctx, `SELECT value FROM app_settings WHERE name = ?`, settingName).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return stored{}, false, nil
	}
	if err != nil {
		return stored{}, false, err
	}
	var st stored
	if err := json.Unmarshal([]byte(raw), &st); err != nil {
		return stored{}, false, fmt.Errorf("%s: %w", settingName, err)
	}
	// The draft's EasyDNS fields are the plan in force's (easydnsdraft.go).
	return withEasyDNSOfApplied(st), true, nil
}

func (p *Provisioner) save(ctx context.Context, st stored) error {
	st.Site = stripSecrets(st.Site)
	if st.Applied != nil {
		a := stripSecrets(*st.Applied)
		st.Applied = &a
	}
	b, err := json.Marshal(st)
	if err != nil {
		return err
	}
	_, err = p.db.ExecContext(ctx, `INSERT INTO app_settings (name, value) VALUES (?, ?) ON DUPLICATE KEY UPDATE value = VALUES(value)`, settingName, string(b))
	if err == nil && p.onSave != nil {
		p.onSave()
	}
	return err
}

// stripSecrets returns a copy of s without the OSPF key and the BGP
// passwords.
func stripSecrets(s core.Site) core.Site {
	c := s.Clone()
	if c.Network.L3 != nil {
		c.Network.L3.AuthKey = ""
	}
	for _, n := range bgpNeighbors(&c) {
		n.Password, n.ClearPassword = "", false
	}
	return c
}

// bgpNeighbors are the site's BGP neighbors: site.bgp's and EasyIMS's.
func bgpNeighbors(s *core.Site) []*core.BGPNeighbor {
	var out []*core.BGPNeighbor
	if s.BGP != nil {
		for i := range s.BGP.Neighbors {
			out = append(out, &s.BGP.Neighbors[i])
		}
	}
	if s.IMS.BGP != nil {
		out = append(out, s.IMS.BGP)
	}
	for i := range s.DNS.BGP {
		out = append(out, &s.DNS.BGP[i])
	}
	return out
}

// bgpSecret is the secret-store name of a BGP neighbor's TCP-MD5 password.
func bgpSecret(addr string) string { return "core.bgp." + addr }

// withSecrets fills the OSPF key and the BGP passwords from the secret
// store when the site uses them and carries none.
func (p *Provisioner) withSecrets(ctx context.Context, s *core.Site) error {
	if p.secrets == nil {
		return nil
	}
	get := func(name string) (string, error) {
		v, err := p.secrets.Get(ctx, name)
		if errors.Is(err, secretstore.ErrNotFound) {
			return "", nil
		}
		return v, err
	}
	for _, n := range bgpNeighbors(s) {
		if n.Password != "" || !n.PasswordSet || n.ClearPassword {
			continue
		}
		v, err := get(bgpSecret(strings.TrimSpace(n.Address)))
		if err != nil {
			return err
		}
		n.Password = v
	}
	l3 := s.Network.L3
	if l3 == nil || l3.AuthKey != "" || strings.ToLower(strings.TrimSpace(l3.Auth)) != core.AuthMD5 {
		return nil
	}
	v, err := get(authKeySecret)
	if err != nil {
		return err
	}
	l3.AuthKey = v
	return nil
}

// State is the core plan as the setup wizard sees it.
type State struct {
	// Site is the draft: what the next deployment writes.
	Site core.Site `json:"site"`
	// Applied is the plan in force (null before the first deployment).
	Applied    *core.Site `json:"applied"`
	Deployed   bool       `json:"deployed"`
	DeployedAt *time.Time `json:"deployed_at" nullable:"true"`
	// Problems are the draft's validation findings on this host.
	Problems []core.Problem `json:"problems"`
	// Defaults is a fresh plan for this host.
	Defaults core.Site `json:"defaults"`
}

// Load returns the draft, the plan in force and the draft's problems.
func (p *Provisioner) Load(ctx context.Context) (*State, error) {
	st, saved, err := p.load(ctx)
	if err != nil {
		return nil, err
	}
	h, err := p.HostFacts(ctx)
	if err != nil {
		return nil, err
	}
	out := &State{Deployed: st.Deployed, DeployedAt: st.DeployedAt, Defaults: core.Defaults(h)}
	switch {
	case saved && st.Saved:
		out.Site = st.Site
	case st.Applied != nil:
		out.Site = st.Applied.Clone()
	default:
		out.Site = out.Defaults.Clone()
	}
	if st.Applied != nil {
		a := st.Applied.Clone()
		out.Applied = &a
	}
	check := out.Site.Clone()
	if err := p.withSecrets(ctx, &check); err != nil {
		return nil, err
	}
	// Checked as this node runs it (an HA node: with its own addresses,
	// halocal.go); shown as stored.
	out.Problems = []core.Problem{}
	node, err := haNode()
	if err != nil {
		out.Problems = append(out.Problems, core.Problem{Severity: core.SeverityError, Message: err.Error()})
	}
	localizeSite(&check, node)
	out.Problems = append(out.Problems, core.Validate(check, localHost(h, check, node))...)
	out.Problems = append(out.Problems, haProblems(check, node)...)
	// Who owns the EasyIMS settings (the link, or the core's admin).
	if owner := p.imsOwnerOf(ctx); owner != "" {
		out.Site.IMS.ManagedBy = owner
		if out.Applied != nil {
			out.Applied.IMS.ManagedBy = owner
		}
	}
	return out, nil
}

// SaveDraft stores wizard input without deploying it. An entered OSPF key
// goes to the secret store; the saved site never holds it.
func (p *Provisioner) SaveDraft(ctx context.Context, s core.Site) (*State, error) {
	st, _, err := p.load(ctx)
	if err != nil {
		return nil, err
	}
	// The EasyIMS settings work the same whichever endpoint saves them
	// (PUT /core/site or /core/ims): turning them on adds and routes the
	// IMS DNNs (core.ApplyIMS).
	ims := s.IMS
	ims.ManagedBy = ""
	// While EasyIMS's link owns the EasyIMS settings, a save keeps them.
	if strings.HasPrefix(p.imsOwnerOf(ctx), "link:") {
		ims = currentIMS(st)
	}
	s.IMS.Enabled = st.Site.IMS.Enabled
	core.ApplyIMS(&s, ims)
	// L2: an N3 address left out is this host's one candidate, if any.
	if h, err := p.HostFacts(ctx); err == nil {
		core.FillN3(&s, h)
	}
	if err := p.storeSecrets(ctx, &s); err != nil {
		return nil, err
	}
	// The SUCI keys change only through /core/suci (suci.go); a plan
	// always has some.
	carrySUCI(st, &s)
	// So are its EasyDNS fields: only the handover changes them.
	carryEasyDNS(st.Applied, &s)
	if _, err := p.ensureSUCI(ctx, &s, st.Applied); err != nil {
		return nil, err
	}
	st.Site, st.Saved, st.FollowNotes = s, true, nil
	if err := p.save(ctx, st); err != nil {
		return nil, err
	}
	return p.Load(ctx)
}

// storeSecrets moves an entered OSPF key and BGP passwords into the secret
// store (and drops the passwords asked to be cleared).
func (p *Provisioner) storeSecrets(ctx context.Context, s *core.Site) error {
	if p.secrets == nil {
		return nil
	}
	for _, n := range bgpNeighbors(s) {
		name := bgpSecret(n.Address)
		switch {
		case n.ClearPassword:
			if err := p.secrets.Delete(ctx, name); err != nil && !errors.Is(err, secretstore.ErrNotFound) {
				return err
			}
			n.PasswordSet, n.ClearPassword = false, false
		case n.Password != "":
			if _, err := p.secrets.Put(ctx, name, n.Password, "TCP-MD5 password of the core's BGP neighbor "+n.Address); err != nil {
				return err
			}
			n.Password, n.PasswordSet = "", true
		}
	}
	l3 := s.Network.L3
	if l3 == nil || l3.AuthKey == "" {
		return nil
	}
	if _, err := p.secrets.Put(ctx, authKeySecret, l3.AuthKey, "OSPF MD5 key of the core's transit link"); err != nil {
		return err
	}
	l3.AuthKey = ""
	return nil
}

// Applied returns the plan in force (nil, false before the first
// deployment). It satisfies the status page's SiteSource.
func (p *Provisioner) Applied() (*core.Site, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	st, _, err := p.load(ctx)
	if err != nil || st.Applied == nil || !st.Deployed {
		return nil, false
	}
	a := st.Applied.Clone()
	return &a, true
}

// HostFacts reads the host's interfaces and default route from the agent.
func (p *Provisioner) HostFacts(ctx context.Context) (core.HostFacts, error) {
	st, err := p.agent.NetState(ctx)
	if err != nil {
		return core.HostFacts{}, err
	}
	h := hostFacts(st, p.mgmtAddr)
	// The CPU count checks the UPF's CPU list (the agent's host call).
	if a, ok := p.agent.(interface {
		Host(context.Context) (*agentapi.HostInfo, error)
	}); ok {
		if hi, err := a.Host(ctx); err == nil && hi != nil {
			h.CPUs = hi.CPUs
		}
	}
	return h, nil
}

func hostFacts(st *agentapi.NetState, mgmt string) core.HostFacts {
	h := core.HostFacts{Interfaces: []core.HostIf{}}
	for _, l := range st.Links {
		if l.Name == "lo" {
			continue
		}
		kind := l.Kind
		if kind == "device" || kind == "" {
			kind = "ethernet"
		}
		hi := core.HostIf{Name: l.Name, Kind: kind, MAC: l.MAC, Up: l.Up, Addresses: []string{}}
		for _, a := range l.Addresses {
			if a.Family == 4 || strings.Contains(a.CIDR, ".") {
				hi.Addresses = append(hi.Addresses, a.CIDR)
			}
		}
		h.Interfaces = append(h.Interfaces, hi)
	}
	for _, r := range st.Routes {
		if (r.Destination == "default" || r.Destination == "0.0.0.0/0") && r.Interface != "" && (r.Table == 0 || r.Table == 254) {
			h.DefaultInterface = r.Interface
			break
		}
	}
	// The management address: the web UI's listen address with its prefix
	// as found on the host.
	if a, err := netip.ParseAddr(mgmt); err == nil {
		h.MgmtAddress = a.String()
		for _, hi := range h.Interfaces {
			for _, c := range hi.Addresses {
				if pf, err := netip.ParsePrefix(c); err == nil && pf.Addr() == a {
					h.MgmtAddress = c
				}
			}
		}
	} else if h.DefaultInterface != "" {
		for _, hi := range h.Interfaces {
			if hi.Name == h.DefaultInterface && len(hi.Addresses) > 0 {
				h.MgmtAddress = hi.Addresses[0]
			}
		}
	}
	return h
}

// mgmtInterface is the interface holding the management address (or the
// default route).
func mgmtInterface(h core.HostFacts) string {
	ip := h.MgmtAddress
	if i := strings.IndexByte(ip, '/'); i >= 0 {
		ip = ip[:i]
	}
	for _, hi := range h.Interfaces {
		for _, c := range hi.Addresses {
			if strings.SplitN(c, "/", 2)[0] == ip {
				return hi.Name
			}
		}
	}
	return h.DefaultInterface
}

// Host is what the setup wizard needs to know about this host.
type Host struct {
	Facts          core.HostFacts `json:"facts"`
	Prerequisites  []Prerequisite `json:"prerequisites"`
	Open5GSVersion string         `json:"open5gs_version"`
	// CoreBuild identifies the installed core (the build stamp).
	CoreBuild core.BuildInfo `json:"core_build" doc:"The installed 4G/5G core: name, upstream version, build version and exact source commit (from the build stamp; the Open5GS packages report an empty commit)"`
}

// Prerequisite is one installed-software check.
type Prerequisite struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail"`
}

// Host returns the host facts, the software checks and the Open5GS version.
func (p *Provisioner) Host(ctx context.Context) (*Host, error) {
	h, err := p.HostFacts(ctx)
	if err != nil {
		return nil, err
	}
	pre, err := p.agent.Prerequisites(ctx)
	if err != nil {
		return nil, err
	}
	out := &Host{Facts: h, Prerequisites: []Prerequisite{}, CoreBuild: core.CoreBuild}
	for _, x := range pre {
		out.Prerequisites = append(out.Prerequisites, Prerequisite{Name: x.Name, OK: x.Installed, Detail: x.Detail})
	}
	if b, err := os.ReadFile(filepath.Join(p.stateDir, "open5gs-version")); err == nil {
		out.Open5GSVersion = strings.TrimSpace(string(b))
	}
	return out, nil
}

// missingSoftware lists what a site needs that the host lacks.
func missingSoftware(pre []agentapi.Prerequisite, s core.Site) []string {
	need := map[string]bool{"": true}
	switch s.CoreType {
	case core.Core4G:
		need[agentapi.PrereqEPC] = true
	case core.Core5G:
		need[agentapi.Prereq5GC] = true
	default:
		need[agentapi.PrereqEPC], need[agentapi.Prereq5GC] = true, true
	}
	if s.Network.Mode == core.ModeL3 || core.EffectiveBGP(s) != nil {
		need[agentapi.PrereqL3] = true // FRR: OSPF in L3, BGP in either mode
	}
	var out []string
	for _, x := range pre {
		if need[x.Group] && !x.Installed {
			d := x.Name
			if x.Detail != "" {
				d += " (" + x.Detail + ")"
			}
			out = append(out, d)
		}
	}
	return out
}

// Allocate assigns /32s from a block (the wizard's "allocate" button).
func Allocate(block, coreType string, keep map[string]string) (map[string]string, []core.Problem) {
	ct := strings.ToLower(strings.TrimSpace(coreType))
	if ct == "" {
		ct = core.CoreBoth
	}
	if ct != core.Core4G && ct != core.Core5G && ct != core.CoreBoth {
		return map[string]string{}, []core.Problem{{Field: "core_type", Message: "Core type must be 4g, 5g or both.", Severity: core.SeverityError}}
	}
	m, err := core.Allocate(block, core.EnabledNFs(ct), keep)
	if err != nil {
		return map[string]string{}, []core.Problem{{Field: "network.l3.block", Message: err.Error(), Severity: core.SeverityError}}
	}
	return m, []core.Problem{}
}

// ctxKey carries a deployment's context marks.
type ctxKey int

const (
	siteKey ctxKey = iota
	deployKey
)

// WithSite marks ctx as acting for site s: the services callback (firewall
// bindings, address checks) then reports s's listeners instead of the plan
// in force. A deployment and its preview use it, so moving a service from
// an address the change removes is not flagged as breaking it.
func WithSite(ctx context.Context, s *core.Site) context.Context {
	return context.WithValue(ctx, siteKey, s)
}

func siteFrom(ctx context.Context) *core.Site {
	s, _ := ctx.Value(siteKey).(*core.Site)
	return s
}

// ErrBusy means a core deployment is running.
var ErrBusy = errors.New("a core deployment is running; wait for it to finish")

// Busy refuses a change while a core deployment runs, except from that
// deployment itself (the network change it makes). It is the network
// service's guard.
func (p *Provisioner) Busy(ctx context.Context) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.running == 0 {
		return nil
	}
	if id, _ := ctx.Value(deployKey).(uint64); id != 0 {
		return nil
	}
	if jobs.JobID(ctx) == p.running {
		return nil
	}
	return fmt.Errorf("%w (job %d)", ErrBusy, p.running)
}

// Running is the deployment job in progress (0: none).
func (p *Provisioner) Running() uint64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.running
}

// component is the configuration-engine component a rendered file belongs
// to ("" for host files the engine doesn't manage).
func component(path string) string {
	switch {
	case strings.HasPrefix(path, "/etc/bind/"), path == core.ResolvedDropIn:
		return core.DNSComponent
	case strings.HasPrefix(path, configengine.Open5GSConfDir+"/") && strings.HasSuffix(path, ".yaml"):
		return strings.TrimSuffix(strings.TrimPrefix(path, configengine.Open5GSConfDir+"/"), ".yaml")
	case strings.HasPrefix(path, "/etc/freeDiameter/"):
		return "freediameter"
	case isChronyFile(path):
		return chronyComponent
	}
	return ""
}

// languageOf names the editor language of a file.
func languageOf(path string) string {
	switch {
	case strings.HasSuffix(path, ".yaml"), strings.HasSuffix(path, ".yml"):
		return "yaml"
	case strings.HasSuffix(path, ".nft"):
		return "shell"
	case strings.HasSuffix(path, ".conf"), strings.HasSuffix(path, ".network"), strings.HasSuffix(path, ".netdev"),
		strings.HasSuffix(path, ".link"), strings.HasSuffix(path, ".service"):
		return "ini"
	}
	return "plaintext"
}

func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}
