package api

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/danielgtaylor/huma/v2"

	"github.com/Easy5GCore/EasyOpen5GS/internal/core"
	"github.com/Easy5GCore/EasyOpen5GS/internal/provision"
)

// siteSchemaErrors validates a plan's JSON as PUT /core/site does.
func siteSchemaErrors(t *testing.T, s core.Site) []string {
	t.Helper()
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	reg := huma.NewMapRegistry("#/components/schemas/", huma.DefaultSchemaNamer)
	sch := reg.Schema(reflect.TypeFor[core.Site](), true, "Site")
	res := &huma.ValidateResult{}
	huma.Validate(reg, sch, huma.NewPathBuffer([]byte{}, 0), huma.ModeWriteToServer, v, res)
	var out []string
	for _, e := range res.Errors {
		out = append(out, e.Error())
	}
	return out
}

// A plan saved with no BGP neighbors came back from GET /core/site with
// "neighbors": null (Clone turns an empty list into nil), and saving that
// same plan back was refused (422 expected array at body.bgp.neighbors):
// the Core page could not save anything. The response now carries [].
func TestCoreSiteRoundTripsEmptyLists(t *testing.T) {
	s := core.Defaults(core.HostFacts{
		Interfaces:       []core.HostIf{{Name: "eth0", Kind: "ethernet", Addresses: []string{"192.0.2.10/24"}}},
		DefaultInterface: "eth0", MgmtAddress: "192.0.2.10/24", CPUs: 8,
	})
	s.BGP = &core.BGP{ASN: 65030, Neighbors: []core.BGPNeighbor{}}
	s = s.Clone()
	if s.BGP.Neighbors != nil {
		t.Skip("Clone keeps empty lists now; the null this test guards against no longer arises")
	}
	if errs := siteSchemaErrors(t, s); !strings.Contains(strings.Join(errs, "\n"), "bgp.neighbors") {
		t.Fatalf("the unfilled plan should fail at bgp.neighbors, got %q", errs)
	}

	st := provision.State{Site: s, Applied: &s}
	got := withEmptyLists(st)
	if got.Site.BGP.Neighbors == nil || got.Applied.BGP.Neighbors == nil {
		t.Fatal("neighbors still nil")
	}
	if errs := siteSchemaErrors(t, got.Site); len(errs) > 0 {
		t.Errorf("GET /core/site's plan is refused when saved back:\n%s", strings.Join(errs, "\n"))
	}
	if errs := siteSchemaErrors(t, *got.Applied); len(errs) > 0 {
		t.Errorf("the applied plan is refused when saved back:\n%s", strings.Join(errs, "\n"))
	}
	if s.BGP.Neighbors != nil {
		t.Error("withEmptyLists changed its input")
	}
}

func TestFillEmptyKeepsRawJSONAndValues(t *testing.T) {
	type inner struct{ L []string }
	type outer struct {
		Raw  json.RawMessage
		M    map[string]inner
		P    *inner
		Keep []int
	}
	o := withEmptyLists(outer{M: map[string]inner{"a": {}}, P: &inner{}, Keep: []int{1}})
	b, err := json.Marshal(o)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"Raw":null`) {
		t.Errorf("raw JSON filled: %s", b)
	}
	if o.M["a"].L == nil || o.P.L == nil || !reflect.DeepEqual(o.Keep, []int{1}) {
		t.Errorf("not filled or changed: %+v", o)
	}
}
