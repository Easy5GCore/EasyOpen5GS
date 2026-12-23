package api

import (
	"testing"
	"time"

	"github.com/Easy5GCore/EasyOpen5GS/internal/easydns"
	"github.com/Easy5GCore/EasyOpen5GS/internal/haendpoint"
)

// The other core node resolves only a fresh request signed with the pair
// key: one or two IPv4 servers, 1 to 16 names.
func TestDNSCheckRequest(t *testing.T) {
	key := []byte("0123456789abcdef0123456789abcdef")
	now := time.Now()
	names := []easydns.LookupName{{Name: "amf.5gc.mnc001.mcc001.3gppnetwork.org.", Type: "A", Data: "192.0.2.8"}}
	sign := func(r easydns.ResolveRequest, k []byte) haendpoint.Signed {
		s, err := haendpoint.SignReport(k, r)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	ok := easydns.ResolveRequest{Kind: easydns.ResolveRequestKind, At: now, Servers: []string{"192.0.2.30", "192.0.2.31"}, Names: names}
	if r, err := checkDNSRequest(key, sign(ok, key), now); err != nil || len(r.Servers) != 2 {
		t.Fatalf("good request: %v", err)
	}
	many := make([]easydns.LookupName, 17)
	for i := range many {
		many[i] = names[0]
	}
	for name, c := range map[string]struct {
		r easydns.ResolveRequest
		k []byte
	}{
		"other key":   {ok, []byte("another key, another pair.......")},
		"wrong kind":  {easydns.ResolveRequest{Kind: "x", At: now, Servers: ok.Servers, Names: names}, key},
		"stale":       {easydns.ResolveRequest{Kind: ok.Kind, At: now.Add(-time.Minute), Servers: ok.Servers, Names: names}, key},
		"no servers":  {easydns.ResolveRequest{Kind: ok.Kind, At: now, Names: names}, key},
		"3 servers":   {easydns.ResolveRequest{Kind: ok.Kind, At: now, Servers: []string{"192.0.2.1", "192.0.2.2", "192.0.2.3"}, Names: names}, key},
		"ipv6 server": {easydns.ResolveRequest{Kind: ok.Kind, At: now, Servers: []string{"2001:db8::1"}, Names: names}, key},
		"a name":      {easydns.ResolveRequest{Kind: ok.Kind, At: now, Servers: []string{"dns.example"}, Names: names}, key},
		"17 names":    {easydns.ResolveRequest{Kind: ok.Kind, At: now, Servers: ok.Servers, Names: many}, key},
	} {
		if _, err := checkDNSRequest(key, sign(c.r, c.k), now); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
