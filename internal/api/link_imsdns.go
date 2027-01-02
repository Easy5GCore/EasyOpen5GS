package api

// EasyIMS's side of the IMS zones on EasyDNS: PUT and GET /link/ims/dns
// (EasyIMS publishes the records of its IMS zones; the core serves them to
// the EasyDNS it owns) and POST /link/dns/lookup (EasyIMS asks the EasyDNS
// servers through the core, which holds the owner token).

import (
	"context"
	"net/http"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"github.com/Easy5GCore/EasyOpen5GS/internal/easydns"
	"github.com/Easy5GCore/EasyOpen5GS/internal/link"
)

// LinkLookupRequest is POST /link/dns/lookup.
type LinkLookupRequest struct {
	Name   string `json:"name" minLength:"1" maxLength:"253" example:"pcscf.ims.mnc001.mcc001.3gppnetwork.org" doc:"The name to look up"`
	Type   string `json:"type,omitempty" required:"false" example:"A" doc:"A, AAAA, NS, SOA, SRV, NAPTR, CNAME, TXT, PTR or MX; default A"`
	Server string `json:"server,omitempty" required:"false" enum:",ns1,ns2,auth,recursive" doc:"ns1 (EasyDNS node a), ns2 (node b), auth or recursive (the floating addresses); default ns1"`
	NoRec  bool   `json:"norec,omitempty" required:"false" doc:"Ask without recursion (what the server holds itself)"`
}

// LinkLookupRR is one record of a lookup's answer.
type LinkLookupRR struct {
	Name string `json:"name"`
	Type string `json:"type"`
	TTL  int    `json:"ttl"`
	Data string `json:"data"`
}

// LinkLookupResult answers POST /link/dns/lookup.
type LinkLookupResult struct {
	Server    string         `json:"server" doc:"ns1, ns2, auth or recursive"`
	Address   string         `json:"address" doc:"Its address"`
	Status    string         `json:"status" doc:"NOERROR, NXDOMAIN, SERVFAIL, REFUSED...; empty when nothing answered"`
	Answer    []LinkLookupRR `json:"answer"`
	Authority []LinkLookupRR `json:"authority"`
	Flags     []string       `json:"flags" doc:"qr, aa (authoritative), rd, ra, ad, tc"`
	RTTMs     int            `json:"rtt_ms"`
	Error     string         `json:"error,omitempty" required:"false" doc:"Why nothing answered"`
}

func linkRRs(l []easydns.LookupRR) []LinkLookupRR {
	out := []LinkLookupRR{}
	for _, r := range l {
		out = append(out, LinkLookupRR{Name: r.Name, Type: r.Type, TTL: r.TTL, Data: r.Data})
	}
	return out
}

func (s *Server) registerLinkIMSDNS() {
	type putIn struct {
		Body link.IMSDNSDoc
	}
	type putOut struct {
		noStore
		Body *link.IMSDNSResult
	}
	huma.Register(s.api, huma.Operation{OperationID: "putLinkIMSDNS", Method: http.MethodPut, Path: "/link/ims/dns", Tags: linkTags,
		Summary: "Publish EasyIMS's IMS zone records to the core (served by the EasyDNS it owns)",
		Description: "The EasyIMS link token. schema easyims.dns/v1: EasyIMS's DNS mode (local or easydns) and the records of every IMS " +
			"zone it serves (names absolute; A, AAAA, CNAME, SRV, NAPTR, TXT, MX, PTR; the SOA and NS are EasyDNS's). Only the IMS " +
			"domain and the ims subdomains of the PLMN zones (and zones under them) are taken: 422 link.dns_zone_foreign for any other " +
			"(the core's own zones above all). Stored content-idempotently (etag); while the core owns EasyDNS the zones go into the " +
			"DNS manifest (GET /link/dns, purpose ims, rule ims.zone) and the PLMN zones stop delegating ims to EasyIMS's DNS. " +
			"published says whether they are served now. 409 link.core_not_deployed before the first deployment; 422 link.invalid " +
			"with errors[]; 422 link.schema_unsupported."},
		func(ctx context.Context, in *putIn) (*putOut, error) {
			l, err := s.imsPeer(ctx)
			if err != nil {
				return nil, err
			}
			r, err := s.d.Link.PutIMSDNS(ctx, l, in.Body)
			if err != nil {
				return nil, s.linkErr(err)
			}
			return &putOut{noStore: linkNoStore, Body: r}, nil
		})

	type getOut struct {
		noStore
		Body *link.IMSDNSStored
	}
	huma.Register(s.api, huma.Operation{OperationID: "getLinkIMSDNS", Method: http.MethodGet, Path: "/link/ims/dns", Tags: linkTags,
		Summary:     "The IMS zone records EasyIMS published last",
		Description: "The EasyIMS link token or a session with config.read. stored=false before the first publication; published: EasyDNS serves them now."},
		func(ctx context.Context, _ *struct{}) (*getOut, error) {
			if _, err := s.imsOrRead(ctx); err != nil {
				return nil, err
			}
			svc, err := s.linkSvc()
			if err != nil {
				return nil, err
			}
			r, err := svc.IMSDNS(ctx)
			if err != nil {
				return nil, s.linkErr(err)
			}
			return &getOut{noStore: linkNoStore, Body: r}, nil
		})

	type lookupIn struct {
		Body LinkLookupRequest
	}
	type lookupOut struct {
		noStore
		Body LinkLookupResult
	}
	huma.Register(s.api, huma.Operation{OperationID: "linkDNSLookup", Method: http.MethodPost, Path: "/link/dns/lookup", Tags: linkTags,
		Summary: "Ask an EasyDNS name server of this core a question (for EasyIMS)",
		Description: "The EasyIMS link token or a session with config.read. The active EasyDNS node runs the query (its lookup tool) at ns1, " +
			"ns2, the floating authoritative or recursive address: what EasyIMS's handover checks before it hands over. No other " +
			"address is asked. 404 easydns.not_adopted when the core owns no EasyDNS."},
		func(ctx context.Context, in *lookupIn) (*lookupOut, error) {
			if _, err := s.imsOrRead(ctx); err != nil {
				return nil, err
			}
			svc, err := s.easydnsSvc()
			if err != nil {
				return nil, err
			}
			r, err := svc.Lookup(ctx, easydns.LookupRequest{Name: in.Body.Name, Type: strings.ToUpper(in.Body.Type), Server: in.Body.Server, NoRec: in.Body.NoRec})
			if err != nil {
				return nil, s.easydnsErr(err)
			}
			flags := r.Flags
			if flags == nil {
				flags = []string{}
			}
			return &lookupOut{noStore: linkNoStore, Body: LinkLookupResult{Server: r.Server, Address: r.Address, Status: r.Status,
				Answer: linkRRs(r.Answer), Authority: linkRRs(r.Authority), Flags: flags, RTTMs: r.RTTms, Error: r.Error}}, nil
		})
}
