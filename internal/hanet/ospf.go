package hanet

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"time"

	"github.com/Easy5GCore/EasyOpen5GS/internal/ha"
	"github.com/Easy5GCore/EasyOpen5GS/internal/network"
)

const vtysh = "vtysh"

// floatTTL is how long the floating addresses read from the replicated
// configuration are reused.
const floatTTL = time.Minute

// floatCache is the set of the floating /32s.
type floatCache struct {
	at   time.Time
	addr map[netip.Addr]bool
}

func (n *Net) setFloating(rf network.RoleFiles) {
	set := map[netip.Addr]bool{}
	for _, as := range rf.Floating {
		for _, a := range as {
			if p, err := netip.ParsePrefix(a); err == nil {
				set[p.Addr()] = true
			}
		}
	}
	n.mu.Lock()
	n.float = floatCache{at: n.now(), addr: set}
	n.mu.Unlock()
}

func (n *Net) isFloating(a netip.Addr) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.float.addr[a]
}

// floatingSet is the floating addresses, read again from the replicated
// configuration when the cached ones are old. An unreadable configuration
// keeps the last set.
func (n *Net) floatingSet(ctx context.Context) (map[netip.Addr]bool, error) {
	n.mu.Lock()
	c := n.float
	n.mu.Unlock()
	if c.addr != nil && n.now().Sub(c.at) < floatTTL {
		return c.addr, nil
	}
	rf, err := n.src.RoleFiles(ctx, network.HA{Node: n.node, Cost: ha.CostNormal})
	if err != nil {
		if c.addr != nil {
			return c.addr, nil
		}
		return nil, fmt.Errorf("the floating addresses: %w", err)
	}
	n.setFloating(rf)
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.float.addr, nil
}

// OSPF reports this node's OSPF view from vtysh.
func (n *Net) OSPF(ctx context.Context) (ha.OSPF, error) {
	nb, err := n.run.Run(ctx, vtysh, "-c", "show ip ospf neighbor json")
	if err != nil {
		return ha.OSPF{}, err
	}
	full, err := FullWithDR(nb, n.node.Transit)
	if err != nil {
		return ha.OSPF{}, err
	}
	out := ha.OSPF{Full: full}
	db, err := n.run.Run(ctx, vtysh, "-c", "show ip ospf database router json")
	if err != nil {
		return out, err
	}
	floating, err := n.floatingSet(ctx)
	if err != nil {
		return out, err
	}
	out.PeerStubsGone, err = PeerStubsGone(db, n.node.Peer.Transit, floating)
	return out, err
}

type ospfNeighbors struct {
	Neighbors map[string][]struct {
		State     string `json:"nbrState"`
		Role      string `json:"role"`
		IfaceName string `json:"ifaceName"`
	} `json:"neighbors"`
}

// FullWithDR parses `show ip ospf neighbor json`: true when a neighbor on
// the transit interface (the one with address transit) is Full and is the
// DR or the BDR. A host with priority 0 is never DR or BDR itself, so the
// segment's DR and BDR are what it must be adjacent to.
func FullWithDR(neighborJSON string, transit netip.Addr) (bool, error) {
	var d ospfNeighbors
	if err := decodeVtysh(neighborJSON, &d); err != nil {
		return false, err
	}
	for _, list := range d.Neighbors {
		for _, nb := range list {
			if !strings.HasSuffix(nb.IfaceName, ":"+transit.String()) || !strings.HasPrefix(nb.State, "Full") {
				continue
			}
			if nb.Role == "DR" || nb.Role == "Backup" {
				return true, nil
			}
		}
	}
	return false, nil
}

type ospfRouterLSAs struct {
	RouterLinkStates struct {
		Areas map[string][]struct {
			AdvertisingRouter string `json:"advertisingRouter"`
			RouterLinks       map[string]struct {
				LinkType string `json:"linkType"`
				Address  string `json:"networkAddress"`
				Mask     string `json:"networkMask"`
			} `json:"routerLinks"`
		} `json:"areas"`
	} `json:"routerLinkStates"`
}

// PeerStubsGone parses `show ip ospf database router json`: true when the
// router-LSA of the peer (advertising router peer) carries none of the
// floating /32 stub links, or when there is no such LSA.
func PeerStubsGone(databaseJSON string, peer netip.Addr, floating map[netip.Addr]bool) (bool, error) {
	var d ospfRouterLSAs
	if err := decodeVtysh(databaseJSON, &d); err != nil {
		return false, err
	}
	for _, lsas := range d.RouterLinkStates.Areas {
		for _, lsa := range lsas {
			if lsa.AdvertisingRouter != peer.String() {
				continue
			}
			for _, l := range lsa.RouterLinks {
				if l.LinkType != "Stub Network" || l.Mask != "255.255.255.255" {
					continue
				}
				if a, err := netip.ParseAddr(l.Address); err == nil && floating[a] {
					return false, nil
				}
			}
		}
	}
	return true, nil
}

// decodeVtysh decodes vtysh's JSON; an empty answer (ospfd without any
// neighbor or LSA prints "{}" or nothing) is an empty document.
func decodeVtysh(s string, v any) error {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	if err := json.Unmarshal([]byte(s), v); err != nil {
		return errors.New("vtysh: unreadable JSON: " + err.Error())
	}
	return nil
}
