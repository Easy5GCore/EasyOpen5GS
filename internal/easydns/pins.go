package easydns

import (
	"context"
	"net/http"
	"time"

	"github.com/Easy5GCore/EasyOpen5GS/internal/tlsutil"
)

// The core pins each EasyDNS node by its public key (SPKI). The node's
// certificate renews with the same key, so the pin holds; a deliberate key
// change is staged on the node first (POST /system/tls/stage) and shows up in
// its GET /owner/role as tls.next_spki, which this core records as the next
// pin and, when it owns the node, acknowledges (POST /owner/pins/ack). The
// pin that learns the next key promotes it, and the old key is refused.

// RoleTLS is the tls block of EasyDNS's GET /owner/role.
type RoleTLS struct {
	SPKI            string `json:"spki"`
	NextSPKI        string `json:"next_spki,omitempty"`
	NextFingerprint string `json:"next_fingerprint,omitempty"`
}

// recordPin keeps what a pinned connection to node learned.
func (s *Service) recordPin(node string, p tlsutil.Pin) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	rec, err := s.d.Store.Load(ctx)
	if err != nil || rec == nil {
		return
	}
	n := rec.node(node)
	if n == nil || (n.Pin != nil && *n.Pin == p) {
		return
	}
	cp := p
	n.Pin = &cp
	if err := s.d.Store.Save(ctx, rec); err != nil {
		s.d.Log.Debug("easydns: keeping the learned pin (a standby cannot write)", "node", node, "err", err)
	}
}

// SyncPins reads every claimed node's key announcement and records a staged
// next key; the owner acknowledges it.
func (s *Service) SyncPins(ctx context.Context) {
	rec, err := s.d.Store.Load(ctx)
	if err != nil || rec == nil || rec.State == StateReleased {
		return
	}
	for i := range rec.Nodes {
		n := &rec.Nodes[i]
		if !n.Claimed || n.Secret == "" {
			continue
		}
		tn := n
		if n.Merged {
			if a := rec.node("a"); a != nil {
				tn = a
			}
		}
		tok, err := s.d.Secrets.Get(ctx, tn.Secret)
		if err != nil {
			continue
		}
		c, err := NewClient(s.d.Dial, n.Endpoint(), tok)
		if err != nil {
			continue
		}
		var role struct {
			Role string   `json:"role"`
			TLS  *RoleTLS `json:"tls"`
		}
		cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		err = c.Do(cctx, Call{Method: http.MethodGet, Path: "/owner/role", Out: &role})
		cancel()
		if err != nil || role.TLS == nil || role.TLS.NextSPKI == "" {
			continue
		}
		next, err := tlsutil.NormPin(role.TLS.NextSPKI)
		if err != nil {
			continue
		}
		cur := tlsutil.Pin{Fingerprint: n.Fingerprint}
		if n.Pin != nil {
			cur = *n.Pin
		}
		if cur.NextSPKI == next {
			continue
		}
		fp, _ := tlsutil.NormPin(role.TLS.NextFingerprint)
		cur.SetNext(next, fp, s.now())
		s.recordPin(n.Node, cur)
		s.d.Log.Info("easydns: recorded the key EasyDNS staged", "node", n.Node)
		if role.Role == "owner" {
			if err := c.Do(ctx, Call{Method: http.MethodPost, Path: "/owner/pins/ack", In: map[string]string{"spki": next}}); err != nil {
				s.d.Log.Warn("easydns: acknowledging the staged key", "node", n.Node, "err", err)
			}
		}
	}
}
