package api

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/Easy5GCore/EasyCore-HA/ownerclaim"
	"github.com/Easy5GCore/EasyOpen5GS/internal/audit"
	"github.com/Easy5GCore/EasyOpen5GS/internal/auth"
	"github.com/Easy5GCore/EasyOpen5GS/internal/easydns"
	"github.com/Easy5GCore/EasyOpen5GS/internal/owner"
	"github.com/Easy5GCore/EasyOpen5GS/internal/tlsutil"
)

// ownerOrSSO returns the owner record when the caller is the owner's token
// or a session the owner opened.
func (s *Server) ownerOrSSO(ctx context.Context, what string) (*owner.Record, error) {
	rec, err := s.d.Owner.Current(ctx)
	if err != nil {
		return nil, s.internal(err)
	}
	if rec == nil {
		return nil, problem(http.StatusNotFound, "owner.not_owned", owner.ErrNotOwned.Error())
	}
	if !owner.Passes(rec, principalFrom(ctx)) {
		return nil, managedProblem(rec, "only its owner token or a sign-in it opened can "+what)
	}
	return rec, nil
}

// ownNode is this node's row: its letter, host name, API URL and the
// fingerprint of its own API certificate.
func (s *Server) ownNode() (owner.NodePin, bool) {
	if s.d.TLS == nil {
		return owner.NodePin{}, false
	}
	ci, err := s.d.TLS.Info()
	if err != nil {
		return owner.NodePin{}, false
	}
	fp, err := ownerclaim.NormFingerprint(ci.Fingerprint)
	if err != nil {
		return owner.NodePin{}, false
	}
	n := owner.NodePin{Letter: "a", Fingerprint: fp, SPKI: ci.SPKI, NextSPKI: ci.NextSPKI, NextFingerprint: ci.NextFingerprint}
	n.Name, _ = os.Hostname()
	var mgmt netip.Addr
	if mode, err := s.d.HA.Mode(); err == nil && mode.Paired {
		n.Letter, mgmt = string(mode.Node.ID), mode.Node.Management
		if mode.Node.Hostname != "" {
			n.Name = mode.Node.Hostname
		}
	}
	u, err := apiURL(s.d.Config.HTTP.Listen, mgmt)
	if err != nil {
		return n, false
	}
	n.URL = u
	return n, true
}

// peerNode is the HA peer's row, read the way the active node already
// verifies its peer: its signed endpoint record (URL, CA), then the leaf
// certificate it presents, verified against that CA.
func (s *Server) peerNode() (owner.NodePin, bool) {
	if s.d.Endpoints == nil || s.d.Endpoints.Peer == nil {
		return owner.NodePin{}, false
	}
	rec, ok := s.d.Endpoints.Peer.PeerRecord()
	if !ok || (rec.Node != "a" && rec.Node != "b") {
		return owner.NodePin{}, false
	}
	u, err := url.Parse(rec.URL)
	if err != nil || u.Host == "" {
		return owner.NodePin{}, false
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM([]byte(rec.CAPEM)) {
		return owner.NodePin{}, false
	}
	conn, err := tls.DialWithDialer(&net.Dialer{Timeout: 3 * time.Second}, "tcp", u.Host,
		&tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS12}) //nolint:gosec // verified below against the peer's CA
	if err != nil {
		return owner.NodePin{}, false
	}
	defer conn.Close()
	certs := conn.ConnectionState().PeerCertificates
	if len(certs) == 0 {
		return owner.NodePin{}, false
	}
	inter := x509.NewCertPool()
	for _, c := range certs[1:] {
		inter.AddCert(c)
	}
	if _, err := certs[0].Verify(x509.VerifyOptions{Roots: pool, Intermediates: inter, DNSName: u.Hostname()}); err != nil {
		return owner.NodePin{}, false
	}
	sp := tlsutil.SPKI(certs[0])
	s.peerSPKI.Store(&sp)
	return owner.NodePin{Letter: rec.Node, Name: rec.Hostname, URL: strings.TrimRight(rec.URL, "/"), Fingerprint: ownerclaim.Fingerprint(certs[0].Raw), SPKI: tlsutil.SPKI(certs[0])}, true
}

// RecordOwnNode writes this node's row (GET /owner/nodes), and, on the
// active node of a pair, the peer's too (a standby's database is a
// read-only replica and cannot write its own).
func (s *Server) RecordOwnNode(ctx context.Context) {
	if s.d.Owner == nil {
		return
	}
	if p, ok := s.peerNode(); ok {
		if _, err := s.d.Owner.PutNode(ctx, p); err != nil {
			s.d.Log.Warn("owner: recording the peer node", "err", err)
		}
	}
	n, ok := s.ownNode()
	if !ok {
		return
	}
	if changed, err := s.d.Owner.PutNode(ctx, n); err != nil {
		s.d.Log.Warn("owner: recording this node", "err", err)
	} else if changed {
		s.d.Log.Info("owner: recorded this node", "letter", n.Letter, "url", n.URL)
	}
}

// RunOwnerNodes records this node's row at startup and whenever its
// certificate or address changes (checked every 30 seconds).
func (s *Server) RunOwnerNodes(ctx context.Context) {
	s.RecordOwnNode(ctx)
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.RecordOwnNode(ctx)
		}
	}
}

// OwnerNodes is GET /owner/nodes.
type OwnerNodes struct {
	Nodes []owner.NodePin `json:"nodes" doc:"Both nodes of the pair (one for a single core), a first"`
}

// OwnerDNSSSO is POST /owner/dns/sso.
type OwnerDNSSSO struct {
	easydns.SSORequest
	Node string `json:"node,omitempty" required:"false" enum:"a,b" doc:"The EasyDNS node to sign in to (absent: the pair's active node)"`
}

func (s *Server) registerOwnerNodes() {
	tags := []string{"owner"}
	huma.Register(s.api, huma.Operation{OperationID: "getOwnerNodes", Method: http.MethodGet, Path: "/owner/nodes", Tags: tags,
		Summary: "Both nodes of this core with their pins (owner token or an owner sign-in)",
		Description: "Each node writes its own row into the replicated management database at startup and whenever its certificate changes, so " +
			"either node answers for both: letter (a or b), host name, API URL and the SHA-256 of its own API leaf certificate (colon-hex uppercase). " +
			"EasyManager calls it over its pinned connection to the claimed node, pins the other node from the answer and calls that node's own " +
			"/owner/sso directly. 409 managed_by_easymanager for any other caller."},
		func(ctx context.Context, _ *struct{}) (*struct{ Body OwnerNodes }, error) {
			if _, err := require(ctx, auth.PermSystemRead); err != nil {
				return nil, err
			}
			if err := s.ownerReady(); err != nil {
				return nil, err
			}
			var ns []owner.NodePin
			if sn, ok := s.d.StandbyAuth.(StandbyNodes); ok && s.standby {
				// A standby answers the owner token only, from the replica: it writes nothing, so its own row is not refreshed here.
				if _, err := s.ownerOnly(ctx, "read the node pins"); err != nil {
					return nil, err
				}
				var err error
				if ns, err = sn.OwnerNodes(ctx); err != nil {
					return nil, s.internal(err)
				}
			} else {
				if _, err := s.ownerOrSSO(ctx, "read the node pins"); err != nil {
					return nil, err
				}
				// This node's own row is always current, even before the next check.
				s.RecordOwnNode(ctx)
				var err error
				if ns, err = s.d.Owner.Nodes(ctx); err != nil {
					return nil, s.internal(err)
				}
			}
			// The keys are read live: this node's own, and the peer's as the last handshake showed it.
			if me, ok := s.ownNode(); ok {
				for i := range ns {
					if ns[i].Letter == me.Letter {
						ns[i].SPKI, ns[i].NextSPKI, ns[i].NextFingerprint = me.SPKI, me.NextSPKI, me.NextFingerprint
					} else if p := s.peerSPKI.Load(); p != nil {
						ns[i].SPKI = *p
					}
				}
			}
			return &struct{ Body OwnerNodes }{Body: OwnerNodes{Nodes: ns}}, nil
		})

	type pinAckIn struct {
		Body struct {
			SPKI string `json:"spki" doc:"The staged key (next_spki of GET /owner/nodes or POST /system/tls/stage) that the owner has recorded as the next pin"`
		}
	}
	huma.Register(s.api, huma.Operation{OperationID: "createOwnerPinAck", Extensions: ownerTokenOnly, Method: http.MethodPost, Path: "/owner/pins/ack", Tags: tags,
		Summary: "The owner confirms it recorded the staged TLS key as the next pin (owner token only)",
		Description: "After POST /system/tls/stage the node shows next_spki. The owner (EasyManager) records it as the next pin of this node and acknowledges here; " +
			"POST /system/tls/activate switches only after the acknowledgement (or with force). 404 owner.not_owned, 409 tls.not_staged, 422 for another SPKI than the staged one."},
		func(ctx context.Context, in *pinAckIn) (*struct{ Body tlsutil.Staged }, error) {
			if _, err := require(ctx, auth.PermSystemRead); err != nil {
				return nil, err
			}
			if err := s.ownerReady(); err != nil {
				return nil, err
			}
			if _, err := s.ownerOnly(ctx, "acknowledge a staged TLS key"); err != nil {
				return nil, err
			}
			if s.d.TLS == nil {
				return nil, huma.Error409Conflict("the UI is served without TLS")
			}
			st, err := s.d.TLS.Ack(in.Body.SPKI, "owner")
			switch {
			case errors.Is(err, tlsutil.ErrNotStaged):
				return nil, problem(http.StatusConflict, "tls.not_staged", err.Error())
			case errors.Is(err, tlsutil.ErrStageMismatch):
				return nil, huma.Error422UnprocessableEntity(err.Error())
			case err != nil:
				return nil, s.internal(err)
			}
			s.auditWrite(ctx, audit.Entry{Action: "owner.pin_ack", TargetType: "certificate", TargetID: st.Fingerprint, Result: audit.ResultSuccess,
				Details: map[string]any{"next_spki": st.SPKI}})
			return &struct{ Body tlsutil.Staged }{Body: *st}, nil
		})

	huma.Register(s.api, huma.Operation{OperationID: "createOwnerDNSSSO", Extensions: ownerTokenOnly, Method: http.MethodPost, Path: "/owner/dns/sso", Tags: tags,
		Summary: "The core relays a sign-in link for an EasyDNS node (owner token only)",
		Description: "For an EasyDNS this core still owns (it has not been transferred to EasyManager yet): the core calls the node's own /owner/sso with the DNS owner token it holds " +
			"and returns that node's one-time link (a path on the node: /sso?ticket=..., 60 seconds, once) and the node with the pin the core holds for it: " +
			"{url, node: {name, letter, url, fingerprint}}. Body: {user, display_name, role, return_to, node}; node (a or b) is optional (absent: the " +
			"pair's active node). Once EasyManager owns EasyDNS (POST /owner/dns/transfer, then its claim) this answers 409 managed_by_easymanager: EasyManager " +
			"signs in to EasyDNS directly with EasyDNS's own /owner/sso. 409 managed_by_easymanager for any other caller, 409 easydns.not_adopted when this core owns no EasyDNS, " +
			"502 easydns.peer_error or easydns.unreachable.",
		DefaultStatus: http.StatusCreated},
		func(ctx context.Context, in *struct{ Body OwnerDNSSSO }) (*struct{ Body *easydns.SSOResult }, error) {
			if _, err := require(ctx, auth.PermSystemRead); err != nil {
				return nil, err
			}
			if err := s.ownerReady(); err != nil {
				return nil, err
			}
			rec, err := s.ownerOnly(ctx, "ask for EasyDNS sign-in links")
			if err != nil {
				return nil, err
			}
			if s.d.EasyDNS == nil {
				return nil, problem(http.StatusServiceUnavailable, "easydns.unavailable", "EasyDNS is not available on this core")
			}
			res, err := s.d.EasyDNS.OwnerSSO(ctx, in.Body.Node, in.Body.SSORequest)
			if err != nil {
				return nil, s.easydnsErr(err)
			}
			s.auditWrite(ctx, audit.Entry{Action: "owner.dns_sso_ticket", TargetType: "easydns", TargetID: res.Node.Letter,
				Details: map[string]any{"user": in.Body.User, "role": in.Body.Role, "manager": rec.Name, "node": res.Node.Letter}})
			return &struct{ Body *easydns.SSOResult }{Body: res}, nil
		})

	huma.Register(s.api, huma.Operation{OperationID: "createOwnerDNSTransfer", Extensions: ownerTokenOnly, Method: http.MethodPost, Path: "/owner/dns/transfer", Tags: tags,
		Summary: "EasyManager takes over the EasyDNS servers this core owns: their transfer code (owner token only)",
		Description: "EasyManager owns every subsystem itself, EasyDNS included. This asks the EasyDNS pair's active node, with the DNS owner token this core holds, " +
			"for a transfer code to EasyManager (EasyDNS POST /owner/transfer) and returns it with EasyDNS's certificate fingerprint and management address: " +
			"{code, fingerprint, address, node, expires_at}. EasyManager shows and pins the fingerprint, then claims EasyDNS directly with the code (the standard " +
			"owner claim, product easymanager; valid one hour, one use). The claim makes EasyManager the owner of EasyDNS and this core its delegate: the same token with " +
			"the role core-delegate, which keeps the DNS plan, the appliances and telecom DNS, and no longer changes EasyDNS's network, HA pair or handover (those " +
			"answer 409 managed_by_easymanager with manager_url). GET /easydns then says owner.role delegate. If EasyManager releases EasyDNS, it goes back to " +
			"this core. 409 managed_by_easymanager for any other caller, 409 easydns.not_adopted, easydns.not_ready (the adoption is not finished) or easydns.already_transferred, " +
			"502 easydns.peer_error or easydns.unreachable.",
		DefaultStatus: http.StatusCreated},
		func(ctx context.Context, _ *struct{}) (*struct{ Body *easydns.TransferResult }, error) {
			if _, err := require(ctx, auth.PermSystemRead); err != nil {
				return nil, err
			}
			if err := s.ownerReady(); err != nil {
				return nil, err
			}
			rec, err := s.ownerOnly(ctx, "hand EasyDNS to EasyManager")
			if err != nil {
				return nil, err
			}
			if s.d.EasyDNS == nil {
				return nil, problem(http.StatusServiceUnavailable, "easydns.unavailable", "EasyDNS is not available on this core")
			}
			res, err := s.d.EasyDNS.Transfer(ctx, "EasyManager "+rec.Name)
			if err != nil {
				return nil, s.easydnsErr(err)
			}
			s.auditWrite(ctx, audit.Entry{Action: "owner.dns_transfer_code", TargetType: "easydns", TargetID: res.Node,
				Details: map[string]any{"manager": rec.Name, "node": res.Node, "fingerprint": res.Fingerprint, "expires_at": res.ExpiresAt}})
			return &struct{ Body *easydns.TransferResult }{Body: res}, nil
		})
}
