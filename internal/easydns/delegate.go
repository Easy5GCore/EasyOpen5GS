package easydns

import (
	"context"
	"net"
	"net/http"
	"time"

	"github.com/Easy5GCore/EasyOpen5GS/internal/cluster"
)

// EasyManager owns the EasyDNS servers itself.
//
// The core adopts EasyDNS (it is the first owner). EasyManager, which owns
// the core, then takes EasyDNS over directly: it asks the core for a
// transfer (Transfer: the core's owner token calls EasyDNS's POST
// /owner/transfer and hands back the one-use code and the node's
// certificate fingerprint), and claims EasyDNS with that code. EasyDNS makes
// EasyManager the owner and turns this core into a delegate: the same token,
// the role core-delegate. The delegate keeps generating the DNS plan (zones
// and records, the appliances and telecom DNS); the servers' network, HA
// pair and the handover are EasyManager's, and EasyDNS answers 409
// managed_by_easymanager to them.
//
// The core learns its role from EasyDNS (GET /owner/role) with every live
// refresh and keeps it in the adoption record (Record.Delegate): its own
// guards then answer the same 409 with the manager's URL without asking.
// A release by EasyManager hands the servers back; the next refresh clears
// the delegate and the core owns them again.

// ManagedCode is the problem code of an owned write by a non-owner.
const ManagedCode = "managed_by_easymanager"

// ProductManager is the owner product of EasyManager.
const ProductManager = "easymanager"

// DelegateRec is the core's delegate state.
type DelegateRec struct {
	Manager    string    `json:"manager" doc:"EasyManager's display name"`
	ManagerURL string    `json:"manager_url,omitempty"`
	Since      time.Time `json:"since"`
}

// OwnerRole is GET /owner/role (EasyDNS).
type OwnerRole struct {
	Role         string   `json:"role"`
	Owned        bool     `json:"owned"`
	OwnerProduct string   `json:"owner_product"`
	OwnerName    string   `json:"owner_name"`
	ManagerURL   string   `json:"manager_url"`
	Manages      []string `json:"manages"`
	ManagedBy    []string `json:"managed_by_owner"`
}

// delegated is the refusal of a change EasyManager owns now (nil when this
// core still owns the servers).
func delegated(rec *Record, what string) error {
	if rec == nil || rec.Delegate == nil {
		return nil
	}
	return &Error{Status: http.StatusConflict, Code: ManagedCode, ManagerURL: rec.Delegate.ManagerURL,
		Detail: "EasyDNS is managed by EasyManager " + rec.Delegate.Manager + ": it, not this core, can " + what + " (this core still manages the DNS plan, the appliances and telecom DNS)"}
}

// syncRole reads this core's role on EasyDNS and keeps Record.Delegate
// following it. A failed read changes nothing.
func (s *Service) syncRole(ctx context.Context, rec *Record, p *Pair) {
	var r OwnerRole
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	err := p.Do(cctx, Call{Method: http.MethodGet, Path: "/owner/role", Out: &r})
	cancel()
	if err != nil {
		return // an older EasyDNS has no /owner/role: this core owns it
	}
	changed := false
	switch {
	case r.Role == "delegate" && r.OwnerProduct == ProductManager:
		d := &DelegateRec{Manager: r.OwnerName, ManagerURL: r.ManagerURL, Since: s.now()}
		if rec.Delegate != nil {
			d.Since = rec.Delegate.Since
		}
		if rec.Delegate == nil || *rec.Delegate != *d {
			rec.Delegate, changed = d, true
		}
	case r.Role == "owner" && rec.Delegate != nil:
		rec.Delegate, changed = nil, true
	}
	if changed && !s.Running() {
		if err := s.d.Store.Save(ctx, rec); err != nil {
			s.d.Log.Warn("easydns: keeping the delegate state", "err", err)
			return
		}
		if rec.Delegate != nil {
			s.d.Log.Info("easydns: EasyManager owns the EasyDNS servers now; this core is their delegate", "manager", rec.Delegate.Manager)
		} else {
			s.d.Log.Info("easydns: EasyManager handed the EasyDNS servers back; this core owns them again")
		}
	}
}

// OwnerView is who owns the EasyDNS servers, as the status and the cluster
// model say it.
type OwnerView struct {
	Role       string `json:"role" enum:"core,delegate" doc:"core: this core owns the EasyDNS servers; delegate: EasyManager owns them and this core manages the DNS plan, the appliances and telecom DNS only"`
	Product    string `json:"product" doc:"The owner's product: easyopen5gs (this core) or easymanager"`
	Name       string `json:"name,omitempty" required:"false" doc:"The owner's name"`
	ManagerURL string `json:"manager_url,omitempty" required:"false" doc:"Where EasyManager's web UI is (delegate only)"`
}

func ownerView(rec *Record) *OwnerView {
	if rec == nil || rec.State == StateReleased {
		return nil
	}
	if d := rec.Delegate; d != nil {
		return &OwnerView{Role: "delegate", Product: ProductManager, Name: d.Manager, ManagerURL: d.ManagerURL}
	}
	return &OwnerView{Role: "core", Product: "easyopen5gs"}
}

func clusterOwner(rec *Record) *cluster.Owner {
	v := ownerView(rec)
	if v == nil {
		return nil
	}
	return &cluster.Owner{Product: v.Product, Name: v.Name, URL: v.ManagerURL}
}

// TransferResult is what EasyManager needs to claim EasyDNS.
type TransferResult struct {
	Code        string    `json:"code" doc:"EasyDNS's transfer code: one use, valid one hour (shown once)"`
	Fingerprint string    `json:"fingerprint" doc:"The EasyDNS node's HTTPS certificate fingerprint (SHA-256): show it, pin it"`
	Address     string    `json:"address" doc:"The management address and port the code names"`
	Node        string    `json:"node" enum:"a,b" doc:"The EasyDNS node that made the code (the pair's active node)"`
	ExpiresAt   time.Time `json:"expires_at"`
}

// Transfer asks the EasyDNS pair's active node for a transfer code to
// EasyManager with the owner token this core holds. The core stays the
// owner until EasyManager claims with the code; the claim turns it into the
// delegate (the next live refresh notices).
func (s *Service) Transfer(ctx context.Context, actor string) (*TransferResult, error) {
	rec, err := s.adopted(ctx)
	if err != nil {
		return nil, err
	}
	if rec.Delegate != nil {
		return nil, errf(http.StatusConflict, "easydns.already_transferred", "EasyManager owns the EasyDNS servers already")
	}
	if rec.State != StateDone {
		return nil, errf(http.StatusConflict, "easydns.not_ready", "the EasyDNS adoption is %s: let it finish before EasyManager takes the servers over", rec.State)
	}
	p, err := s.ownPair(ctx, rec)
	if err != nil {
		return nil, err
	}
	var out struct {
		Code string `json:"code"`
		Info struct {
			Address     string    `json:"address"`
			Fingerprint string    `json:"fingerprint"`
			ExpiresAt   time.Time `json:"expires_at"`
		} `json:"info"`
	}
	c := p.Node(p.Current())
	host, _, _ := net.SplitHostPort(net.JoinHostPort(c.EP.Address, "0"))
	err = p.Do(ctx, Call{Method: http.MethodPost, Path: "/owner/transfer", In: map[string]string{"to_product": ProductManager, "address": host}, Out: &out})
	s.audit(ctx, "easydns.transfer", actor, map[string]any{"node": p.Current(), "address": out.Info.Address}, err)
	if err != nil {
		return nil, peerErr(err)
	}
	return &TransferResult{Code: out.Code, Fingerprint: out.Info.Fingerprint, Address: out.Info.Address, Node: p.Current(), ExpiresAt: out.Info.ExpiresAt}, nil
}
