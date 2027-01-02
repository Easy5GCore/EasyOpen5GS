package api

import (
	"context"
	"errors"
	"time"

	"github.com/Easy5GCore/EasyCore-HA/hactl"
	"github.com/Easy5GCore/EasyOpen5GS/internal/audit"
	"github.com/Easy5GCore/EasyOpen5GS/internal/link"
	"github.com/Easy5GCore/EasyOpen5GS/internal/version"
)

// secretSealer keeps the pairing retry window's token in the secret store
// (encrypted at rest); the sealed handle is the secret's name.
type secretSealer struct{ d *Deps }

func (s secretSealer) Seal(identity string, plaintext []byte) ([]byte, error) {
	if _, err := s.d.Secrets.Put(context.Background(), identity, string(plaintext), "EasyIMS pairing retry (10 minutes)"); err != nil {
		return nil, err
	}
	return []byte(identity), nil
}

func (s secretSealer) Open(_ string, sealed []byte) ([]byte, error) {
	v, err := s.d.Secrets.Get(context.Background(), string(sealed))
	return []byte(v), err
}

// NewLink builds the EasyIMS link service from the API's dependencies and
// makes the provisioner ask it who owns the EasyIMS settings. nil without
// a provisioner.
func NewLink(d Deps) *link.Service {
	if d.Core == nil || d.DB == nil || d.Auth == nil {
		return nil
	}
	ld := link.Deps{Store: link.SQLStore{DB: d.DB}, Devices: link.SQLDeviceStore{DB: d.DB}, Core: d.Core, Principals: d.Auth, Log: d.Log, Version: version.Version}
	if d.Jobs != nil {
		ld.Jobs = d.Jobs
	}
	if d.Secrets != nil {
		ld.Sealer = secretSealer{d: &d}
	}
	if d.SubsStatus.Subscribers != nil {
		ld.Subs = d.SubsStatus.Subscribers
	}
	if d.TLS != nil {
		tls := d.TLS
		ld.CAPEM = func() ([]byte, error) {
			pem, _, err := tls.CA()
			return pem, err
		}
	} else {
		ld.CAPEM = func() ([]byte, error) { return nil, errors.New("no certificate store") }
	}
	if d.Audit != nil {
		al := d.Audit
		ld.Audit = func(ctx context.Context, action, actor string, details map[string]any, err error) {
			e := audit.Entry{Actor: audit.Actor{Type: "token", Name: actor}, Action: action, TargetType: "link", Details: details, Result: resultOf(err), Error: errText(err)}
			if a := actorOf(ctx); a.Name != "" {
				e.Actor = a
			}
			_ = al.Write(ctx, e)
		}
	}
	if st := d.SubsStatus.Status; st != nil {
		ld.BGPStates = func(ctx context.Context) map[string]string {
			out := map[string]string{}
			if cs := st.Status(ctx); cs != nil {
				for _, n := range cs.BGP.Neighbors {
					out[n.Address] = n.State
				}
			}
			return out
		}
		ld.CoreStatus = func(ctx context.Context) link.CoreStatus {
			out := link.CoreStatus{NFsDown: []string{}, UpdatedAt: time.Now().UTC()}
			cs := st.Status(ctx)
			if cs == nil {
				return out
			}
			out.Deployed = cs.Deployed
			out.ENBs, out.GNBs, out.UEs4G, out.UEs5G, out.Sessions = cs.RAN.ENBs, cs.RAN.GNBs, cs.RAN.UEs4G, cs.RAN.UEs5G, cs.RAN.Sessions
			for _, nf := range cs.NFs {
				if nf.Enabled && nf.ActiveState != "active" {
					out.NFsDown = append(out.NFsDown, nf.NF)
				}
			}
			return out
		}
	}
	hac := d.HA
	ld.Pair = func(context.Context) *link.PairView { return pairView(hac) }
	ld.ClientIP = clientIP
	if d.Endpoints != nil {
		ld.APINodes = func(ctx context.Context) []link.CoreAPINode { return d.Endpoints.Nodes(ctx, pairView(hac)) }
	}
	if d.Agent != nil {
		ag := d.Agent
		ld.Time = func(ctx context.Context) link.TimeStatus {
			out := link.TimeStatus{Sources: []string{}}
			ts, err := ag.TimeState(ctx)
			if err != nil || ts == nil {
				return out
			}
			out.Synchronised = ts.Synchronized
			if ts.Tracking != nil {
				out.OffsetMs = ts.Tracking.Offset * 1000
			}
			for _, src := range ts.Sources {
				if src.State == "*" || src.State == "+" {
					out.Sources = append(out.Sources, src.Name)
				}
			}
			return out
		}
	}
	ld.LiveNames = d.Core.LiveNames
	svc := link.New(ld)
	d.Core.SetIMSOwner(svc.Owner)
	d.Core.SetOnSave(svc.CoreChanged)
	return svc
}

// pairView is the node's HA pair for the core manifest: nil on a single
// node (or when node.yaml can't be read: the manifest then shows one
// speaker, as before pairs existed). The roles come from the controller's
// status file; a stale status, or a peer the controller does not hear, is
// "unknown".
func pairView(c hactl.Control) *link.PairView {
	mode, err := c.Mode()
	if err != nil || !mode.Paired {
		return nil
	}
	v := &link.PairView{Node: mode.Node, Role: "unknown", PeerRole: "unknown"}
	st, fresh, err := c.ReadStatus()
	fresh = fresh && err == nil
	if fresh {
		if st.Role != "" {
			v.Role = string(st.Role)
		}
		if !st.Peer.Lost && st.Peer.Role != "" {
			v.PeerRole = string(st.Peer.Role)
		}
	}
	v.Report = pairReport(mode.Node, v.Role, v.PeerRole, st, fresh, time.Now())
	return v
}
