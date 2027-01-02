package alerts

import (
	"fmt"
	"strings"
)

// NF is one network function of the deployed core.
type NF struct {
	Key, Title, Unit string
	Enabled          bool
	ActiveState      string
	Listeners        []Listener
}

// Listener is a socket the function should have.
type Listener struct {
	Role, Proto, Address string
	Port                 int
	Listening            bool
}

// NFConditions returns the network function conditions (rule nf_metrics):
// an enabled function whose unit is not active, and an active one that does
// not listen where it should (a missing metrics listener means its figures
// cannot be scraped). Nothing is reported while no plan is deployed.
func NFConditions(deployed bool, nfs []NF) []Alert {
	if !deployed {
		return nil
	}
	var out []Alert
	for _, n := range nfs {
		if !n.Enabled {
			continue
		}
		name := n.Title
		if name == "" {
			name = n.Key
		}
		switch n.ActiveState {
		case "active":
		case "activating", "reloading":
			continue
		default:
			out = append(out, cond(RuleNFMetrics, n.Key+":unit", SevCritical, name+" is down", fmt.Sprintf("The unit %s is %s.", n.Unit, orUnknown(n.ActiveState))))
			continue
		}
		var missing, noMetrics []string
		for _, l := range n.Listeners {
			if l.Listening {
				continue
			}
			s := fmt.Sprintf("%s %s %s:%d", l.Role, l.Proto, l.Address, l.Port)
			if l.Role == "metrics" {
				noMetrics = append(noMetrics, s)
			} else {
				missing = append(missing, s)
			}
		}
		if len(missing) > 0 {
			out = append(out, cond(RuleNFMetrics, n.Key+":listen", SevWarning, name+" does not listen on every address", "Not bound: "+strings.Join(missing, ", ")+"."))
		}
		if len(noMetrics) > 0 {
			out = append(out, cond(RuleNFMetrics, n.Key+":metrics", SevWarning, name+" exports no metrics", "The metrics endpoint is not bound: "+strings.Join(noMetrics, ", ")+". Its figures cannot be scraped."))
		}
	}
	return out
}

func orUnknown(s string) string {
	if s == "" {
		return "unknown"
	}
	return s
}
