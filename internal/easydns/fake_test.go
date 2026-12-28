package easydns

// A fake EasyDNS (two nodes that can form a pair) over real HTTPS with a
// certificate of its own per node, so the pinned client and the owner claim
// run exactly as against EasyDNS. It implements the calls the core makes,
// with EasyDNS's answers and problem codes (easydns-ha-integration §4).

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Easy5GCore/EasyCore-HA/ownerclaim"
	"github.com/Easy5GCore/EasyOpen5GS/internal/jobs"
)

// fakeDB is what a node's MariaDB holds (node b's is replaced by node a's
// at the join).
type fakeDB struct {
	instanceID string
	hostname   string
	owner      *OwnerRecord
	tokens     map[string]bool
	model      json.RawMessage
	plan       json.RawMessage
	applied    json.RawMessage
	deployed   bool
	pending    bool
	version    int64
	sysVersion string // GET /system (empty: not served)
	sources    []Source
}

type fakeNode struct {
	w          *fakeWorld
	id         string
	srv        *httptest.Server
	fp         string
	offer      *ownerclaim.Offer
	db         *fakeDB
	pendingTx  *NetworkTx
	pendingMod json.RawMessage
	txs        []NetworkTx
	joinCode   string
	calls      []string
}

type fakeWorld struct {
	t          *testing.T
	mu         sync.Mutex
	nodes      map[string]*fakeNode
	paired     bool
	active     string
	session    *HAPairSession
	polls      int
	failJoin   bool
	coreID     string
	corePaired bool
	answer     string
	jobs       int64
	// fail makes the next call of a path answer this problem.
	fail map[string]*Problem
	// busy makes the next N calls of a path answer 503 "a DNS deployment
	// is running" (EasyDNS refuses a network change meanwhile).
	busy map[string]int
	// links are the pairing links EasyDNS was given.
	links []string
	// routes are the OSPF routes EasyDNS learns; routeHolds is how many
	// more reads still list them (-1: always).
	routes     []string
	routeHolds int
	// bgpDown keeps the BGP sessions Active; noPoolRoutes leaves the RIB empty.
	bgpDown, noPoolRoutes bool
	// clusterSwitch serves POST /ha/cluster/switchover (a newer EasyDNS);
	// switchIns are its bodies. peerIneligible says the peer is not eligible.
	clusterSwitch, peerIneligible bool
	switchIns                     []json.RawMessage
	// manager is the EasyManager that took EasyDNS over (an owner transfer
	// claimed): GET /owner/role says delegate for the core's token. noRole
	// makes the node an older EasyDNS without GET /owner/role.
	manager *struct{ name, url string }
	noRole  bool
}

func selfSigned(t *testing.T, ip string) (tls.Certificate, string) {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: "easydns-" + ip},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &k.PublicKey, k)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: k}, ownerclaim.Fingerprint(der)
}

func newWorld(t *testing.T, corePaired bool) *fakeWorld {
	w := &fakeWorld{t: t, nodes: map[string]*fakeNode{}, coreID: "core-1", corePaired: corePaired, answer: "203.0.113.8", fail: map[string]*Problem{}}
	for _, id := range []string{"a", "b"} {
		n := &fakeNode{w: w, id: id, db: &fakeDB{instanceID: "edns-" + id, hostname: "easydns-" + id, tokens: map[string]bool{},
			model: json.RawMessage(`{"interfaces":[{"name":"ens18","kind":"ethernet","enabled":true,"dhcp4":false,"dhcp6":false,"accept_ra":false,"addresses":["198.51.100.30/24"]}],"routes":[]}`),
			plan:  json.RawMessage(`{"schema":1,"server":{"listeners":[{"address":"198.51.100.30","role":"both"}],"recursion":{"enabled":false,"dnssec_validation":"auto"},"logging":{},"statistics":{}},"zones":[]}`)}}
		n.db.applied = n.db.plan
		cert, fp := selfSigned(t, id)
		n.fp = fp
		n.srv = httptest.NewUnstartedServer(http.HandlerFunc(n.serve))
		n.srv.TLS = &tls.Config{Certificates: []tls.Certificate{cert}}
		n.srv.StartTLS()
		t.Cleanup(n.srv.Close)
		w.nodes[id] = n
		n.newCode()
	}
	return w
}

// newCode opens an owner code on the node (Integrations, owner).
func (n *fakeNode) newCode() string {
	ap := netip.MustParseAddrPort(strings.TrimPrefix(n.srv.URL, "https://"))
	o, err := ownerclaim.EasyDNS.NewOffer(ap, n.fp, time.Now(), 0)
	if err != nil {
		n.w.t.Fatal(err)
	}
	n.offer = o
	return o.Code()
}

func (n *fakeNode) code() string { return n.offer.Code() }

func (n *fakeNode) count(prefix string) int {
	n.w.mu.Lock()
	defer n.w.mu.Unlock()
	c := 0
	for _, x := range n.calls {
		if strings.HasPrefix(x, prefix) {
			c++
		}
	}
	return c
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func problem(w http.ResponseWriter, status int, code, detail string) {
	if status == http.StatusTooManyRequests {
		w.Header().Set("Retry-After", "1")
	}
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"type": "urn:easydns:problem:" + code, "code": code, "status": status, "detail": detail})
}

func problemFull(w http.ResponseWriter, p *Problem) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(p.Status)
	_ = json.NewEncoder(w).Encode(map[string]any{"type": "urn:easydns:problem:" + p.Code, "code": p.Code, "status": p.Status, "title": p.Title, "detail": p.Detail, "errors": p.Errors})
}

func etag(b []byte) string {
	s := sha256.Sum256(b)
	return `"` + hex.EncodeToString(s[:6]) + `"`
}

func canon(raw json.RawMessage) string {
	var v any
	_ = json.Unmarshal(raw, &v)
	stripSchema(v)
	b, _ := json.Marshal(v)
	return string(b)
}

func (n *fakeNode) other() *fakeNode {
	if n.id == "a" {
		return n.w.nodes["b"]
	}
	return n.w.nodes["a"]
}

func (n *fakeNode) serve(w http.ResponseWriter, r *http.Request) {
	n.w.mu.Lock()
	defer n.w.mu.Unlock()
	path := strings.TrimPrefix(r.URL.Path, "/api/v1")
	key := r.Method + " " + path
	n.calls = append(n.calls, key)
	if c := n.w.busy[n.id+" "+key]; c > 0 {
		n.w.busy[n.id+" "+key] = c - 1
		problemFull(w, &Problem{Status: 503, Code: "dns.deploy_running", Detail: "a DNS deployment is running; wait for it to finish (job 36)"})
		return
	}
	if p := n.w.fail[n.id+" "+key]; p != nil {
		delete(n.w.fail, n.id+" "+key)
		problemFull(w, p)
		return
	}
	var body map[string]any
	var raw json.RawMessage
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&raw)
		_ = json.Unmarshal(raw, &body)
	}
	now := time.Now()
	switch key {
	case "POST /owner/claim/hello":
		var h ownerclaim.Hello
		_ = json.Unmarshal(raw, &h)
		if n.db.owner != nil {
			problem(w, 409, "owner.already_owned", "owned")
			return
		}
		if n.offer == nil {
			problem(w, 404, "owner.no_code", "no code")
			return
		}
		rep, err := n.offer.AcceptHello(h, ownerclaim.NodeInfo{InstanceID: n.db.instanceID, Hostname: n.db.hostname, Version: "1.0.0", Address: n.offer.Address, Fingerprint: n.fp}, now)
		if err != nil {
			e := err.(*ownerclaim.Error)
			problem(w, e.Status, e.Code, e.Msg)
			return
		}
		writeJSON(w, 200, rep)
		return
	case "POST /owner/claim":
		var c ownerclaim.Claim
		_ = json.Unmarshal(raw, &c)
		if n.db.owner != nil {
			problem(w, 409, "owner.already_owned", "owned")
			return
		}
		acc, err := n.offer.AcceptClaim(c, now)
		if err != nil {
			e := err.(*ownerclaim.Error)
			problem(w, e.Status, e.Code, e.Msg)
			return
		}
		n.offer.MarkUsed(now)
		b := make([]byte, 4)
		_, _ = rand.Read(b)
		prefix := hex.EncodeToString(b)
		tok := "edns_" + prefix + "_" + hex.EncodeToString(append(b, b...))
		n.db.tokens = map[string]bool{tok: true}
		n.db.owner = &OwnerRecord{InstanceID: c.Owner.InstanceID, Name: c.Owner.Name, Product: c.Owner.Product, CallerAddresses: c.Owner.CallerAddresses, TokenPrefix: prefix}
		n.offer = nil
		rep, _ := acc.Reply(tok, prefix, "easyopen5gs-owner", ownerclaim.NodeInfo{InstanceID: n.db.instanceID, Hostname: n.db.hostname, Version: "1.0.0"})
		writeJSON(w, 200, rep)
		return
	case "GET /ha/role":
		hr := HARole{Paired: n.w.paired, Node: n.id, Role: "unknown"}
		if n.w.paired {
			hr.Role = "standby"
			if n.w.active == n.id {
				hr.Role = "active"
			}
		}
		writeJSON(w, 200, hr)
		return
	}
	// Signed-in calls.
	tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if n.w.paired && n.w.active != n.id {
		problem(w, 503, "ha.standby", "this node is the standby")
		return
	}
	if !n.db.tokens[tok] {
		problem(w, 401, "auth.token_invalid", "unknown token")
		return
	}
	switch {
	case key == "GET /system" && n.db.sysVersion != "":
		writeJSON(w, 200, map[string]any{"version": n.db.sysVersion + " (abc1234)", "db_ok": true})
	case key == "GET /owner":
		st := OwnerStatus{Owned: n.db.owner != nil, Owner: n.db.owner, InstanceID: n.db.instanceID}
		writeJSON(w, 200, st)
	case key == "GET /owner/role" && !n.w.noRole:
		role := map[string]any{"role": "owner", "owned": true, "owner_product": "easyopen5gs", "owner_name": "core", "manages": []string{"network"}, "managed_by_owner": []string{}}
		if m := n.w.manager; m != nil {
			role = map[string]any{"role": "delegate", "owned": true, "owner_product": "easymanager", "owner_name": m.name, "manager_url": m.url,
				"manages": []string{"sources"}, "managed_by_owner": []string{"network", "ha", "handover"}}
		}
		writeJSON(w, 200, role)
	case key == "POST /owner/transfer":
		if n.w.manager != nil {
			problem(w, 409, "owner.transfer_unavailable", "an owner transfer needs an owner that is not the new owner yet")
			return
		}
		n.calls = append(n.calls, "transfer:"+string(raw))
		writeJSON(w, 201, map[string]any{"code": "edns-owner1:TRANSFER", "info": map[string]any{"address": "127.0.0.1:" + strings.TrimPrefix(n.srv.URL[strings.LastIndex(n.srv.URL, ":"):], ":"),
			"fingerprint": n.fp, "expires_at": time.Now().Add(time.Hour), "transfer_to": "easymanager"}})
	case key == "POST /owner/sso":
		var in SSORequest
		b, _ := json.Marshal(raw)
		_ = json.Unmarshal(b, &in)
		n.calls = append(n.calls, "sso:"+in.User+":"+in.Role)
		writeJSON(w, 201, map[string]any{"url": "/sso?ticket=t-" + n.id, "expires_at": time.Now().Add(time.Minute)})
	case key == "POST /owner/release":
		rec := n.db.owner
		n.db.owner, n.db.tokens = nil, map[string]bool{}
		writeJSON(w, 200, rec)
	case key == "GET /network":
		st := map[string]any{"model": n.db.model}
		if n.pendingTx != nil {
			st["pending"] = n.pendingTx
		}
		writeJSON(w, 200, st)
	case key == "POST /network/preview":
		writeJSON(w, 200, NetworkPreview{Changed: canon(raw) != canon(n.db.model), Problems: []string{}, Warnings: []string{"routing changes"}})
	case key == "POST /network/apply":
		if n.pendingTx != nil {
			problem(w, 409, "conflict", "another change is pending")
			return
		}
		m, _ := json.Marshal(body["model"])
		n.pendingMod = m
		n.pendingTx = &NetworkTx{ID: fmt.Sprintf("20261222t1000%02d-abcdef", len(n.txs)), Status: "pending", Deadline: now.Add(3 * time.Minute).Format(time.RFC3339)}
		writeJSON(w, 200, n.pendingTx)
	case strings.HasPrefix(key, "POST /network/transactions/") && strings.HasSuffix(key, "/confirm"):
		if n.pendingTx == nil {
			problem(w, 502, "bad_gateway", "not waiting for confirmation")
			return
		}
		n.db.model = n.pendingMod
		tx := *n.pendingTx
		tx.Status = "committed"
		n.txs = append(n.txs, tx)
		n.pendingTx = nil
		writeJSON(w, 200, tx)
	case key == "GET /network/transactions":
		writeJSON(w, 200, n.txs)
	case key == "GET /ha/prerequisites":
		ln := ReadNetwork(n.db.model)
		writeJSON(w, 200, HAPrerequisites{ReadyToPair: n.id == "a" && ln.Loopback != "", ReadyToJoin: n.id == "b", Version: "1.0.0",
			Network: PairNetwork{TransitInterface: ln.TransitInterface}, Checks: []HAPrereq{{Name: "network", OK: ln.Loopback != "" || n.id == "b"}}})
	case key == "POST /ha/pairing/offer":
		b := make([]byte, 6)
		_, _ = rand.Read(b)
		n.joinCode = "JOIN-" + hex.EncodeToString(b)
		writeJSON(w, 200, HAOffer{ID: "o1", State: "open", Code: n.joinCode, Fingerprint: n.fp, Hostname: n.db.hostname})
	case key == "POST /ha/pairing/session":
		var st HAPairStart
		_ = json.Unmarshal(raw, &st)
		peer := n.other()
		same := peer.db.owner != nil && n.db.owner != nil && peer.db.owner.InstanceID == n.db.owner.InstanceID
		if st.Code != peer.joinCode || st.Fingerprint != peer.fp {
			problem(w, 403, "forbidden", "wrong join code")
			return
		}
		n.w.session = &HAPairSession{ID: "s1", Mode: "pair", Phase: "checked", Checks: []HACheck{{Name: "Both nodes have the same owner", OK: same}, {Name: "The joining node's management address", OK: false, Warning: true}}}
		writeJSON(w, 200, n.w.session)
	case key == "POST /ha/pairing/session/confirm", key == "POST /ha/pairing/session/retry":
		n.w.session.Phase, n.w.session.Stage, n.w.polls = "running", "adopt", 0
		writeJSON(w, 200, n.w.session)
	case key == "GET /ha/pairing":
		out := HAPairing{Session: n.w.session}
		if s := n.w.session; s != nil && s.Phase == "running" {
			n.w.polls++
			switch {
			case n.w.failJoin && n.w.polls >= 1:
				n.w.failJoin = false
				s.Phase, s.Stage, s.Error = "failed", "join", "node b did not answer"
			case n.w.polls >= 2:
				s.Phase, s.Stage = "done", "join"
				n.w.paired, n.w.active = true, "a"
				n.other().db = n.db // node b's database is replaced by node a's
			default:
				s.Stage = "bundle"
				s.Local = &Progress{Kind: "pair", State: "running", Steps: []ProgressStep{{Name: "adopt", State: "done"}, {Name: "bundle", State: "running"}}}
			}
		}
		writeJSON(w, 200, out)
	case key == "GET /ha/status":
		peer := "b"
		if n.id == "b" {
			peer = "a"
		}
		zones := []HAZoneSerial{{Zone: "5gc.example", Serial: n.db.version}}
		writeJSON(w, 200, HAStatusBody{Paired: n.w.paired, Status: HAStatus{Node: n.id, Role: "active", Updated: now, Peer: HAPeerView{Node: peer, Role: "standby", Eligible: !n.w.peerIneligible, CaughtUp: true, IdentityOK: true, SeenLink: now}},
			Pair: &HAPairState{Version: n.db.version, Zones: zones, Standby: &HARenderStatus{State: "done", Version: n.db.version, Zones: zones}}})
	case key == "GET /network/routing/status":
		m, _ := decode(n.db.model)
		b := child(child(m, "routing"), "bgp")
		st := map[string]any{"bfd": []any{}}
		if b != nil {
			nbs := []map[string]any{}
			for _, e := range list(b, "neighbors") {
				x := e.(obj)
				state := "Established"
				if n.w.bgpDown {
					state = "Active"
				}
				nbs = append(nbs, map[string]any{"address": x["address"], "description": x["description"], "remote_as": x["remote_asn"], "state": state, "up_ms": 60000, "received": 2, "accepted": 2, "sent": 0, "bfd": "up"})
			}
			st["bgp"] = map[string]any{"asn": b["asn"], "neighbors": nbs}
		}
		writeJSON(w, 200, st)
	case key == "GET /network/routing/rib":
		out := []map[string]any{}
		m, _ := decode(n.db.model)
		if b := child(child(m, "routing"), "bgp"); b != nil && !n.w.bgpDown && !n.w.noPoolRoutes {
			for _, e := range list(b, "neighbors") {
				x := e.(obj)
				for _, a := range strs(child(x, "import")["accept"]) {
					out = append(out, map[string]any{"prefix": strings.Fields(a)[0], "protocol": "bgp", "selected": true, "installed": true, "next_hops": []string{fmt.Sprint(x["address"])}})
				}
			}
		}
		writeJSON(w, 200, out)
	case key == "GET /network/routing/ospf/routes":
		out := []map[string]any{}
		if n.w.routeHolds != 0 {
			for _, p := range n.w.routes {
				out = append(out, map[string]any{"prefix": p, "area": "0.0.0.0", "installed": true})
			}
			if n.w.routeHolds > 0 {
				n.w.routeHolds--
			}
		}
		writeJSON(w, 200, out)
	case key == "POST /ha/standby/sync":
		writeJSON(w, 200, HAPairState{Version: n.db.version, Standby: &HARenderStatus{State: "done", Version: n.db.version}})
	case key == "POST /ha/switchover":
		n.w.active = n.other().id
		writeJSON(w, 200, HASwitchoverResult{Accepted: true, Reason: "switching"})
	case key == "POST /ha/cluster/switchover" && n.w.clusterSwitch:
		n.w.switchIns = append(n.w.switchIns, raw)
		n.w.active = n.other().id
		writeJSON(w, 200, HASwitchoverResult{Accepted: true, Reason: "switching to node " + n.other().id})
	case key == "GET /sources":
		writeJSON(w, 200, SourceList{Sources: append([]Source{}, n.db.sources...)})
	case key == "POST /sources/pair":
		l, _ := body["link"].(string)
		n.w.links = append(n.w.links, l)
		if !strings.HasPrefix(l, "eo5glink://") || !strings.Contains(l, "kind=easydns") {
			problem(w, 422, "sources.link_invalid", "not a pairing link")
			return
		}
		src := Source{ID: fmt.Sprintf("src%d", len(n.w.links)), InstanceID: n.w.coreID, Name: "core", State: "linked", Policy: "auto", Revision: 3, AcceptedRevision: 3,
			Zones: 2, Records: 9, HA: n.w.corePaired, Nodes: []SourceNode{{Node: "a", PinState: "verified", Answering: true}}}
		if n.w.corePaired {
			src.Nodes = append(src.Nodes, SourceNode{Node: "b", PinState: "verified"})
		}
		n.db.sources = append(n.db.sources, src)
		writeJSON(w, 201, src)
	case strings.HasPrefix(key, "GET /sources/"):
		id := strings.TrimPrefix(key, "GET /sources/")
		for _, s := range n.db.sources {
			if s.ID == id {
				writeJSON(w, 200, s)
				return
			}
		}
		problem(w, 404, "sources.not_found", "no such source")
	case strings.HasPrefix(key, "DELETE /sources/"):
		id := strings.TrimPrefix(key, "DELETE /sources/")
		for i, s := range n.db.sources {
			if s.ID == id {
				n.db.sources = append(n.db.sources[:i], n.db.sources[i+1:]...)
				writeJSON(w, 200, map[string]any{"note": "unpaired"})
				return
			}
		}
		problem(w, 404, "sources.not_found", "no such source")
	case key == "GET /dns/plan":
		w.Header().Set("ETag", etag(n.db.plan))
		writeJSON(w, 200, map[string]any{"plan": n.db.plan, "applied": n.db.applied, "deployed": n.db.deployed, "pending": n.db.pending, "saved": true})
	case key == "PUT /dns/plan":
		if im := r.Header.Get("If-Match"); im != "" && im != etag(n.db.plan) {
			problem(w, 412, "dns.precondition", "the draft changed")
			return
		}
		n.db.plan, n.db.pending = json.RawMessage(canon(raw)), true
		writeJSON(w, 200, map[string]any{"plan": n.db.plan})
	case key == "POST /dns/plan/preview":
		p, _ := json.Marshal(body["plan"])
		writeJSON(w, 200, map[string]any{"expect": etag([]byte(canon(p))), "problems": []any{map[string]any{"field": "server.name_servers", "severity": "warning", "message": "ns1 is in no primary zone"}}})
	case key == "POST /dns/plan/deploy":
		if body["expect"] != etag([]byte(canon(n.db.plan))) {
			problem(w, 409, "dns.stale", "the plan changed")
			return
		}
		n.db.applied, n.db.deployed, n.db.pending = n.db.plan, true, false
		n.db.version++
		n.w.jobs++
		writeJSON(w, 202, DNSDeploy{JobID: n.w.jobs})
	case strings.HasPrefix(key, "GET /jobs/"):
		id, _ := strconv.Atoi(strings.TrimPrefix(key, "GET /jobs/"))
		writeJSON(w, 200, Job{ID: int64(id), Status: "succeeded"})
	case key == "GET /dns/status":
		writeJSON(w, 200, map[string]any{"deployed": n.db.deployed, "pending": n.db.pending, "named": map[string]any{"active": true},
			"zones": []ZoneStatus{{Zone: "5gc.example", Serial: n.db.version, LiveSerial: n.db.version, Loaded: true}}})
	case key == "POST /dns/lookup":
		writeJSON(w, 200, map[string]any{"status": "NOERROR", "answer": []map[string]any{{"name": body["name"], "type": "A", "data": n.w.answer}}})
	default:
		problem(w, 404, "not_found", "no route "+key)
	}
}

// ------------------------------------------------------------- the core

type fakeCore struct {
	paired bool
}

func (c fakeCore) Self(context.Context) (CoreSelf, error) {
	s := CoreSelf{InstanceID: "core-1", Name: "core-west", Version: "1.0.0", Paired: c.paired,
		Nodes:           []ownerclaim.OwnerNode{{Name: "a", URL: "https://198.51.100.5:8443", Fingerprint: strings.Repeat("AB:", 31) + "AB"}},
		CallerAddresses: []string{"127.0.0.1", "198.51.100.5"}}
	if c.paired {
		s.Node = "a"
		s.Nodes = append(s.Nodes, ownerclaim.OwnerNode{Name: "b", URL: "https://198.51.100.6:8443", Fingerprint: strings.Repeat("CD:", 31) + "CD"})
		s.CallerAddresses = append(s.CallerAddresses, "198.51.100.6")
	}
	return s, nil
}

func (c fakeCore) Facts(context.Context) (CoreFacts, error) {
	return CoreFacts{UEPools: []string{"10.45.0.0/24"}, Addresses: []string{"198.51.100.5", "192.0.2.5"}, Zones: []string{"5gc.mnc001.mcc001.3gppnetwork.org"},
		UpstreamRID: "192.0.2.1", LinkHost: "198.51.100.5:8443"}, nil
}

type fakeLink struct {
	mu      sync.Mutex
	active  bool
	allowed []string
	minted  int
	unlinks int
}

func (l *fakeLink) Mint(context.Context, string, string) (string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.minted++
	l.active, l.allowed = true, []string{"127.0.0.1/32"}
	return "eo5glink://198.51.100.5:8443?v=1&code=SECRETCODE-1234-5678&pin=sha256:abc&exp=2026-12-22T10:15:00Z&kind=easydns", nil
}
func (l *fakeLink) Active(context.Context) (bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.active, nil
}
func (l *fakeLink) AllowedSources(context.Context) ([]string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string{}, l.allowed...), nil
}
func (l *fakeLink) SetAllowedSources(_ context.Context, s []string, _ string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.allowed = s
	return nil
}
func (l *fakeLink) Unlink(context.Context, string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.active = false
	l.unlinks++
	return nil
}
func (l *fakeLink) Names(context.Context) ([]LookupName, error) {
	return []LookupName{{Name: "amf.5gc.mnc001.mcc001.3gppnetwork.org.", Type: "A", Data: "203.0.113.8"}}, nil
}

type fakeSecrets struct {
	mu sync.Mutex
	m  map[string]string
}

func (s *fakeSecrets) Put(_ context.Context, name, value, _ string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.m[name] = value
	return true, nil
}
func (s *fakeSecrets) Get(_ context.Context, name string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.m[name]
	if !ok {
		return "", fmt.Errorf("not found")
	}
	return v, nil
}
func (s *fakeSecrets) Delete(_ context.Context, name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.m, name)
	return nil
}

// fakeJobs runs a job's steps in the background and records its notes.
type fakeJobs struct {
	mu    sync.Mutex
	id    uint64
	notes []string
	// queue holds a channel per started job not yet waited for, in start order. A job may start another (a DNS
	// change during an adoption): waiting only for the latest channel raced with that and could return while the
	// first job was still running.
	queue []chan error
}

func (j *fakeJobs) Start(ctx context.Context, spec jobs.Spec) (uint64, error) {
	j.mu.Lock()
	j.id++
	id := j.id
	done := make(chan error, 1)
	j.queue = append(j.queue, done)
	j.mu.Unlock()
	go func() {
		sc := &jobs.StepContext{Context: context.WithoutCancel(ctx), JobID: id, Values: map[string]any{}, Log: jobs.NewPrelude()}
		sc.Detail = func(s string) {
			j.mu.Lock()
			j.notes = append(j.notes, sc.Log.Scrub(s))
			j.mu.Unlock()
		}
		var err error
		for _, s := range spec.Steps {
			if err = s.Do(sc); err != nil {
				break
			}
		}
		done <- err
	}()
	return id, nil
}

// wait waits for every job started so far, and any they start, and returns the first one's error.
func (j *fakeJobs) wait(t *testing.T) error {
	t.Helper()
	deadline := time.After(20 * time.Second)
	var first error
	got := false
	for {
		j.mu.Lock()
		if len(j.queue) == 0 {
			j.mu.Unlock()
			return first
		}
		done := j.queue[0]
		j.queue = j.queue[1:]
		j.mu.Unlock()
		select {
		case err := <-done:
			if !got {
				first, got = err, true
			}
		case <-deadline:
			t.Fatal("the job did not finish")
			return nil
		}
	}
}

type harness struct {
	w       *fakeWorld
	s       *Service
	store   *MemStore
	secrets *fakeSecrets
	link    *fakeLink
	jobs    *fakeJobs
}

func newHarness(t *testing.T, corePaired bool) *harness {
	h := &harness{w: newWorld(t, corePaired), store: &MemStore{}, secrets: &fakeSecrets{m: map[string]string{}}, link: &fakeLink{}, jobs: &fakeJobs{}}
	h.s = New(Deps{Store: h.store, Secrets: h.secrets, Core: fakeCore{paired: corePaired}, Link: h.link, Jobs: h.jobs,
		Poll: 5 * time.Millisecond, BusyStep: 2 * time.Millisecond, BusyWait: 2 * time.Second, PrereqWait: 2 * time.Second, PairWait: 3 * time.Second, VerifyWait: 2 * time.Second, DeployWait: 2 * time.Second,
		ClaimEvery: 5 * time.Millisecond})
	return h
}

func (h *harness) rec(t *testing.T) *Record {
	t.Helper()
	r, err := h.store.Load(context.Background())
	if err != nil || r == nil {
		t.Fatalf("no record: %v", err)
	}
	return r
}
