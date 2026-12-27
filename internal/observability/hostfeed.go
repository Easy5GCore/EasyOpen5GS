package observability

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// HostFeed holds the node-exporter metrics of cluster hosts that have no
// Prometheus of their own (the ePDG nodes, EasyManager's host). EasyManager
// reads each host's exporter through that host's API and pushes the text here
// (PUT /observability/hosts/{host}); Prometheus scrapes it back from the
// loopback listener (job "cluster_hosts") with HTTP service discovery, so no
// exporter is opened to the network and no file or firewall rule is written.
type HostFeed struct {
	// Now is the clock (tests set it).
	Now func() time.Time

	mu    sync.Mutex
	hosts map[string]*feedHost
}

type feedHost struct {
	info FedHost
	text []byte
}

// FedHost describes one fed host.
type FedHost struct {
	Host    string    `json:"host" doc:"The host's name (the instance label): ePDG-A, manager"`
	Product string    `json:"product" doc:"The product on the host: EasyCore-ePDG, EasyManager"`
	Pair    string    `json:"pair" doc:"The pair the host belongs to (core, ims, dns, epdg); empty for EasyManager"`
	Node    string    `json:"node" doc:"a or b; empty for EasyManager"`
	At      time.Time `json:"at" doc:"When the metrics were last pushed"`
	Bytes   int       `json:"bytes" doc:"Size of the pushed metrics"`
}

// HostFeedMaxBytes limits one push.
const HostFeedMaxBytes = 8 << 20

// HostFeedStale is how long a push stays fresh; an older one is answered 503,
// so Prometheus marks the host down (up == 0) when EasyManager stops pushing.
const HostFeedStale = 60 * time.Second

// HostNameRe is what a host name may be: it becomes a label value and a URL path part.
var HostNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,39}$`)

var labelValueRe = regexp.MustCompile(`^[A-Za-z0-9._-]{0,40}$`)

func (f *HostFeed) now() time.Time {
	if f.Now != nil {
		return f.Now()
	}
	return time.Now()
}

// Put stores a host's metrics, replacing the previous push.
func (f *HostFeed) Put(info FedHost, text []byte) error {
	if !HostNameRe.MatchString(info.Host) {
		return fmt.Errorf("the host name may hold letters, digits, dot, dash and underscore (1 to 40)")
	}
	for _, v := range []string{info.Product, info.Pair, info.Node} {
		if !labelValueRe.MatchString(v) {
			return fmt.Errorf("product, pair and node may hold letters, digits, dot, dash and underscore (up to 40)")
		}
	}
	if len(text) == 0 || len(text) > HostFeedMaxBytes {
		return fmt.Errorf("the metrics must be 1 byte to %d MiB", HostFeedMaxBytes>>20)
	}
	if !strings.Contains(string(text[:min(len(text), 1<<20)]), "node_") {
		return fmt.Errorf("these are not node-exporter metrics (no node_ series)")
	}
	info.At, info.Bytes = f.now().UTC(), len(text)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.hosts == nil {
		f.hosts = map[string]*feedHost{}
	}
	f.hosts[info.Host] = &feedHost{info: info, text: append([]byte(nil), text...)}
	return nil
}

// Delete forgets a host; it reports whether it was fed.
func (f *HostFeed) Delete(host string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, ok := f.hosts[host]
	delete(f.hosts, host)
	return ok
}

// List returns the fed hosts by name.
func (f *HostFeed) List() []FedHost {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]FedHost, 0, len(f.hosts))
	for _, h := range f.hosts {
		out = append(out, h.info)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Host < out[j].Host })
	return out
}

// HostFeedPrefix is where the feed is served on the metrics listener.
const HostFeedPrefix = "/hosts/"

// ServeHTTP answers Prometheus: /hosts/sd is the HTTP service discovery list,
// /hosts/m/{host} the host's metrics.
func (f *HostFeed) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.URL.Path == HostFeedPrefix+"sd":
		self := r.Host
		out := []TargetGroup{}
		for _, h := range f.List() {
			out = append(out, TargetGroup{Targets: []string{self}, Labels: map[string]string{
				"__metrics_path__": HostFeedPrefix + "m/" + h.Host,
				"instance":         h.Host, "host": h.Host, "product": h.Product, "pair": h.Pair, "node": h.Node}})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(out)
	case strings.HasPrefix(r.URL.Path, HostFeedPrefix+"m/"):
		host := strings.TrimPrefix(r.URL.Path, HostFeedPrefix+"m/")
		f.mu.Lock()
		h := f.hosts[host]
		var text []byte
		var at time.Time
		if h != nil {
			text, at = h.text, h.info.At
		}
		f.mu.Unlock()
		if h == nil || f.now().Sub(at) > HostFeedStale {
			http.Error(w, "no fresh metrics from this host", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		_, _ = io.Copy(w, strings.NewReader(string(text)))
	default:
		http.NotFound(w, r)
	}
}

// MetricsMux serves the loopback metrics listener: the MongoDB metrics at
// /metrics and the host feed under /hosts/.
func MetricsMux(m http.Handler, f *HostFeed) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/metrics", m)
	mux.Handle(HostFeedPrefix, f)
	return mux
}

// StandbyMetricsMux serves the loopback listener of a standby node: only the host feed under /hosts/ (the MongoDB
// metrics need the database, which a standby does not open, so /metrics is not there).
func StandbyMetricsMux(f *HostFeed) http.Handler {
	mux := http.NewServeMux()
	mux.Handle(HostFeedPrefix, f)
	return mux
}
