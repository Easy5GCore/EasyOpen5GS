package easydns

import (
	"context"
	"net"
	"net/http"
	"strconv"
)

// SSORequest is what EasyManager asks the core to have an EasyDNS node
// open for one of its users (the same body as the node's POST /owner/sso).
type SSORequest struct {
	User        string `json:"user"`
	DisplayName string `json:"display_name,omitempty"`
	Role        string `json:"role"`
	ReturnTo    string `json:"return_to,omitempty"`
}

// SSONode names the EasyDNS node that made the link, with the pin
// EasyManager uses to reach it.
type SSONode struct {
	Name        string `json:"name" doc:"The node's host name, or EasyDNS a / EasyDNS b"`
	Letter      string `json:"letter" enum:"a,b"`
	URL         string `json:"url" doc:"https://address:port of the node"`
	Fingerprint string `json:"fingerprint" doc:"The node's HTTPS leaf certificate pin (SHA-256, colon-hex uppercase)"`
}

// SSOResult is the node's one-time sign-in link and the node.
type SSOResult struct {
	URL  string  `json:"url" doc:"A path on that node: /sso?ticket=..., one use, 60 seconds"`
	Node SSONode `json:"node"`
}

// OwnerSSO asks an EasyDNS node (node "a" or "b"; empty: the pair's active
// node) for a sign-in link with the owner token the core holds for it.
func (s *Service) OwnerSSO(ctx context.Context, node string, in SSORequest) (*SSOResult, error) {
	rec, err := s.d.Store.Load(ctx)
	if err != nil {
		return nil, err
	}
	if rec == nil || rec.State == StateReleased {
		return nil, errf(http.StatusConflict, "easydns.not_adopted", "this core owns no EasyDNS servers")
	}
	if err := delegated(rec, "sign people in (EasyManager is the owner: it signs in to EasyDNS directly, with EasyDNS's own owner SSO)"); err != nil {
		return nil, err
	}
	p, err := s.pairClient(ctx, rec)
	if err != nil {
		return nil, err
	}
	var c *Client
	if node != "" {
		if c = p.Node(node); c == nil {
			return nil, errf(http.StatusNotFound, "easydns.no_such_node", "EasyDNS has no node %q", node)
		}
	} else {
		p.FindActive(ctx)
		c = p.Node(p.Current())
	}
	var out struct {
		URL string `json:"url"`
	}
	if err := c.Do(ctx, Call{Method: http.MethodPost, Path: "/owner/sso", In: in, Out: &out}); err != nil {
		return nil, peerErr(err)
	}
	n := rec.node(c.EP.Node)
	name := "EasyDNS " + c.EP.Node
	if n != nil && n.Hostname != "" {
		name = n.Hostname
	}
	return &SSOResult{URL: out.URL, Node: SSONode{Name: name, Letter: c.EP.Node,
		URL: "https://" + net.JoinHostPort(c.EP.Address, strconv.Itoa(c.EP.Port)), Fingerprint: c.EP.Fingerprint}}, nil
}
