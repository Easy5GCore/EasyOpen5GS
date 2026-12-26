package easydns

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Easy5GCore/EasyCore-HA/ownerclaim"
	"github.com/Easy5GCore/EasyOpen5GS/internal/tlsutil"
)

// ProblemError is one entry of an EasyDNS problem's errors[] (a field and
// what is wrong with it).
type ProblemError struct {
	Location string `json:"location,omitempty"`
	Message  string `json:"message"`
}

// Problem is an EasyDNS error answer (application/problem+json). Match on
// Code, never on Detail.
type Problem struct {
	Status     int
	Code       string
	Title      string
	Detail     string
	Errors     []ProblemError
	RetryAfter int
	// ManagerURL is EasyDNS's manager_url on managed_by_easymanager.
	ManagerURL string
}

// Error names the status, the code, the title and detail, and every
// errors[] location and message, so a validation failure is readable.
func (p *Problem) Error() string {
	head := fmt.Sprintf("EasyDNS answered %d %s", p.Status, p.Code)
	var parts []string
	if p.Title != "" {
		parts = append(parts, p.Title)
	}
	if p.Detail != "" && p.Detail != p.Title {
		parts = append(parts, p.Detail)
	}
	if len(parts) > 0 {
		head += ": " + strings.Join(parts, ": ")
	}
	if len(p.Errors) > 0 {
		var es []string
		for _, e := range p.Errors {
			switch {
			case e.Location != "" && e.Message != "":
				es = append(es, e.Location+": "+e.Message)
			case e.Message != "":
				es = append(es, e.Message)
			case e.Location != "":
				es = append(es, e.Location)
			}
		}
		if len(es) > 0 {
			head += " (" + strings.Join(es, "; ") + ")"
		}
	}
	return head
}

// IsProblem reports whether err is an EasyDNS problem with that status
// (0: any) and code ("": any).
func IsProblem(err error, status int, code string) bool {
	var p *Problem
	if !errors.As(err, &p) {
		return false
	}
	return (status == 0 || p.Status == status) && (code == "" || p.Code == code)
}

// TransportError is a call that got no answer (refused, timed out, TLS).
type TransportError struct{ Err error }

func (e *TransportError) Error() string { return "EasyDNS did not answer: " + e.Err.Error() }
func (e *TransportError) Unwrap() error { return e.Err }

// IsTransport reports whether err is a call that got no answer.
func IsTransport(err error) bool {
	var t *TransportError
	return errors.As(err, &t)
}

// Endpoint is one EasyDNS node as the core reaches it: its management
// address and port, pinned to its HTTPS leaf certificate.
type Endpoint struct {
	Node        string `json:"node"`
	Address     string `json:"address"`
	Port        int    `json:"port"`
	Fingerprint string `json:"fingerprint"`
	// Pin is what the core learned about the node's key (nil: only the fingerprint of the code is known).
	Pin *tlsutil.Pin `json:"pin,omitempty"`
}

// Base is the node's API base URL (https://address:port/api/v1).
func (e Endpoint) Base() string {
	return "https://" + net.JoinHostPort(e.Address, strconv.Itoa(e.Port)) + "/api/v1"
}

// EndpointOf is the endpoint an owner code names.
func EndpointOf(node string, c ownerclaim.Code) Endpoint {
	return Endpoint{Node: node, Address: c.Address.Addr().String(), Port: int(c.Address.Port()), Fingerprint: c.Fingerprint}
}

// Client calls one EasyDNS node.
type Client struct {
	EP    Endpoint
	Token string
	HTTP  *http.Client
}

// DefaultTimeout bounds one call (a long poll adds its wait).
const DefaultTimeout = 30 * time.Second

// Dialer makes the HTTP client of an endpoint (tests replace it).
type Dialer func(ep Endpoint, timeout time.Duration) (*http.Client, error)

// pinSink stores what a pinned connection learned (the Service sets it).
var pinSink atomic.Pointer[func(node string, p tlsutil.Pin)]

// PinnedDialer is the real dialer: HTTPS pinned to the node's public key
// (SPKI), so a renewal that keeps the key goes unnoticed. A pin that holds
// only the certificate fingerprint of the owner code learns the SPKI on the
// first good connection; a staged next key is accepted next to the current
// one until the node serves it.
func PinnedDialer(ep Endpoint, timeout time.Duration) (*http.Client, error) {
	fp, err := ownerclaim.NormFingerprint(ep.Fingerprint)
	if err != nil {
		return nil, err
	}
	p := tlsutil.Pin{Fingerprint: fp}
	if ep.Pin != nil {
		p = *ep.Pin
		if p.Fingerprint == "" {
			p.Fingerprint = fp
		}
	}
	pinned := tlsutil.NewPinned(p, func(np tlsutil.Pin) {
		if f := pinSink.Load(); f != nil {
			go (*f)(ep.Node, np)
		}
	})
	pinned.Err = ownerclaim.EasyDNS.FingerprintError()
	cfg := &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: true, //nolint:gosec // replaced by the pin below
		VerifyPeerCertificate: pinned.Verify}
	return &http.Client{Timeout: timeout, Transport: &http.Transport{TLSClientConfig: cfg, Proxy: nil}}, nil
}

// NewClient is a client of ep with the token ("" for public calls).
func NewClient(d Dialer, ep Endpoint, token string) (*Client, error) {
	if d == nil {
		d = PinnedDialer
	}
	hc, err := d(ep, DefaultTimeout)
	if err != nil {
		return nil, err
	}
	return &Client{EP: ep, Token: token, HTTP: hc}, nil
}

// Call is one request.
type Call struct {
	Method string
	Path   string // under /api/v1, e.g. /owner
	Query  url.Values
	Header http.Header
	In     any
	Out    any
	// RespHeader, when set, receives the answer's headers.
	RespHeader *http.Header
	// Wait extends the timeout (a long poll).
	Wait time.Duration
}

// Do runs a call. A non-2xx answer is a *Problem; no answer is a
// *TransportError. The token is never put in an error.
func (c *Client) Do(ctx context.Context, call Call) error {
	u := c.EP.Base() + call.Path
	if len(call.Query) > 0 {
		u += "?" + call.Query.Encode()
	}
	var body io.Reader
	if call.In != nil {
		b, err := json.Marshal(call.In)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	if call.Wait > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, DefaultTimeout+call.Wait)
		defer cancel()
	}
	req, err := http.NewRequestWithContext(ctx, call.Method, u, body)
	if err != nil {
		return err
	}
	for k, vs := range call.Header {
		for _, v := range vs {
			req.Header.Add(k, v)
		}
	}
	if call.In != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	hc := c.HTTP
	if call.Wait > 0 {
		cp := *hc
		cp.Timeout = DefaultTimeout + call.Wait
		hc = &cp
	}
	resp, err := hc.Do(req)
	if err != nil {
		if ownerclaim.EasyDNS.IsFingerprintError(err) {
			return &TransportError{Err: ownerclaim.EasyDNS.FingerprintError()}
		}
		return &TransportError{Err: scrubURL(err)}
	}
	defer resp.Body.Close()
	rb, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if call.RespHeader != nil {
		*call.RespHeader = resp.Header.Clone()
	}
	if resp.StatusCode/100 != 2 {
		var p struct {
			Code       string         `json:"code"`
			Detail     string         `json:"detail"`
			Title      string         `json:"title"`
			RetryAfter int            `json:"retry_after"`
			Errors     []ProblemError `json:"errors"`
			ManagerURL string         `json:"manager_url"`
		}
		_ = json.Unmarshal(rb, &p)
		pr := &Problem{Status: resp.StatusCode, Code: p.Code, Title: p.Title, Detail: p.Detail, Errors: p.Errors, RetryAfter: p.RetryAfter, ManagerURL: p.ManagerURL}
		if pr.RetryAfter == 0 {
			pr.RetryAfter, _ = strconv.Atoi(resp.Header.Get("Retry-After"))
		}
		return pr
	}
	if call.Out == nil || len(rb) == 0 || resp.StatusCode == http.StatusNoContent {
		return nil
	}
	if raw, ok := call.Out.(*json.RawMessage); ok {
		*raw = append((*raw)[:0], rb...)
		return nil
	}
	return json.Unmarshal(rb, call.Out)
}

// scrubURL drops the URL from a *url.Error (it holds no secret, but the
// message is clearer without it).
func scrubURL(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}

// ------------------------------------------------------------- the pair

// Pair calls an EasyDNS pair (or a single node) with one token: the active
// node first; on 503 ha.standby or no answer it asks every node's public
// GET /ha/role and switches to the active one.
type Pair struct {
	mu      sync.Mutex
	nodes   []*Client
	public  []*Client
	current int
}

// NewPair is a pair client over the endpoints (node a first), all with the
// same token.
func NewPair(d Dialer, eps []Endpoint, token string) (*Pair, error) {
	p := &Pair{}
	for _, ep := range eps {
		c, err := NewClient(d, ep, token)
		if err != nil {
			return nil, err
		}
		pc, err := NewClient(d, ep, "")
		if err != nil {
			return nil, err
		}
		p.nodes, p.public = append(p.nodes, c), append(p.public, pc)
	}
	if len(p.nodes) == 0 {
		return nil, errors.New("no EasyDNS node")
	}
	return p, nil
}

// Current is the node the pair client calls now.
func (p *Pair) Current() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.nodes[p.current].EP.Node
}

// Node is the token client of one node ("a" or "b"), nil when unknown.
func (p *Pair) Node(id string) *Client {
	for _, c := range p.nodes {
		if c.EP.Node == id {
			return c
		}
	}
	return nil
}

// Do runs a call on the active node, following a switchover.
func (p *Pair) Do(ctx context.Context, call Call) error {
	p.mu.Lock()
	c := p.nodes[p.current]
	p.mu.Unlock()
	err := c.Do(ctx, call)
	if err == nil || len(p.nodes) < 2 || !(IsProblem(err, http.StatusServiceUnavailable, "ha.standby") || IsTransport(err)) {
		return err
	}
	if !p.FindActive(ctx) {
		return err
	}
	p.mu.Lock()
	n := p.nodes[p.current]
	p.mu.Unlock()
	if n == c {
		return err
	}
	return n.Do(ctx, call)
}

// FindActive asks every node's GET /ha/role and makes the active one
// current. It reports whether one was found.
func (p *Pair) FindActive(ctx context.Context) bool {
	for i, c := range p.public {
		var r HARole
		cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		err := c.Do(cctx, Call{Method: http.MethodGet, Path: "/ha/role", Out: &r})
		cancel()
		if err == nil && (!r.Paired || r.Role == "active") {
			p.mu.Lock()
			p.current = i
			p.mu.Unlock()
			return true
		}
	}
	return false
}

// Roles reads every node's public GET /ha/role (nil entry: no answer).
func (p *Pair) Roles(ctx context.Context) map[string]*HARole {
	out := map[string]*HARole{}
	for _, c := range p.public {
		var r HARole
		cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		err := c.Do(cctx, Call{Method: http.MethodGet, Path: "/ha/role", Out: &r})
		cancel()
		if err != nil {
			out[c.EP.Node] = nil
			continue
		}
		out[c.EP.Node] = &r
	}
	return out
}

// validIPv4 reports whether s is an IPv4 address.
func validIPv4(s string) bool {
	a, err := netip.ParseAddr(s)
	return err == nil && a.Is4()
}
