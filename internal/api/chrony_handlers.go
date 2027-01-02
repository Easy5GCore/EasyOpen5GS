package api

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"github.com/Easy5GCore/EasyOpen5GS/internal/agentapi"
	"github.com/Easy5GCore/EasyOpen5GS/internal/audit"
	"github.com/Easy5GCore/EasyOpen5GS/internal/auth"
	"github.com/Easy5GCore/EasyOpen5GS/internal/catalog"
	"github.com/Easy5GCore/EasyOpen5GS/internal/chronyconf"
	"github.com/Easy5GCore/EasyOpen5GS/internal/core"
)

// The Chrony page: every chrony.conf directive as a form (the table in
// internal/chronyconf, documented by chrony.conf(5) of the installed chrony
// through the settings catalog), edited in the chrony component's shared
// draft and applied with the configuration editor's review (chronyd checks
// the staged files first).

// ChronyDirectiveDoc is one directive of the table with its manual text.
type ChronyDirectiveDoc struct {
	chronyconf.Directive
	// Intro is the manual's text before the list of options.
	Intro string `json:"intro"`
	// Description is the manual's full text of the directive.
	Description string `json:"description"`
	Syntax      string `json:"syntax,omitempty"`
	URL         string `json:"url,omitempty"`
	// Docs are the manual's options (for refclock: the drivers, each with
	// its own options as Sub).
	Docs []catalog.Option `json:"docs"`
}

// ChronySpec is the Chrony page's form definition.
type ChronySpec struct {
	Version    string               `json:"version" doc:"The chrony release whose manual the catalog holds"`
	Groups     []string             `json:"groups"`
	Directives []ChronyDirectiveDoc `json:"directives"`
	// Own files: where new lines go (sources, everything else) and the
	// core plan's NTP service file.
	OwnSources  string `json:"own_sources"`
	OwnConf     string `json:"own_conf"`
	NTPRoleFile string `json:"ntp_role_file"`
	NTSDir      string `json:"nts_dir"`
}

// ChronyNTP is the core plan's NTP service, as the Chrony page shows it.
type ChronyNTP struct {
	// Address is the NTP service address of the deployed plan ("" when it
	// has none).
	Address string `json:"address"`
	// Draft is the address of the saved (not yet deployed) plan.
	Draft string `json:"draft"`
	Mode  string `json:"mode" doc:"l2 or l3"`
	File  string `json:"file"`
}

// ChronyConfigView is the chrony configuration as chronyd reads it: from
// the draft where the draft changes a file, else the live file.
type ChronyConfigView struct {
	chronyconf.Config
	// Draft lists the files the draft changes.
	Draft []string `json:"draft"`
	// Stale lists the draft's files whose live file changed outside the
	// draft (a hand edit) on a line the draft changes too: the view shows
	// the draft's copy of them, without that edit, until the draft is
	// rebased, discarded, or applied with an answer per line.
	Stale []string  `json:"stale" doc:"Draft files whose live file changed (a hand edit) on a line the draft also changes: shown as the draft has them, without that edit; Review & apply asks per line (the live line is the default), or rebase or discard the draft"`
	NTP   ChronyNTP `json:"ntp"`
}

// ChronyChangesRequest edits the draft.
type ChronyChangesRequest struct {
	Changes []chronyconf.LineChange `json:"changes" minItems:"1" maxItems:"100"`
}

// NTSIssueRequest issues an NTS server certificate from the appliance CA.
type NTSIssueRequest struct {
	Name     string   `json:"name" pattern:"^[a-z0-9][a-z0-9-]{0,31}$" doc:"File name: <name>.crt and <name>.key in /etc/chrony/nts"`
	DNSNames []string `json:"dns_names" required:"false" maxItems:"16" doc:"Names clients use for the NTS-KE server"`
	IPs      []string `json:"ips" required:"false" maxItems:"16" doc:"Addresses clients use (an NTS client checks the name or address it was given)"`
}

var dnsNameRe = regexp.MustCompile(`^(\*\.)?[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?(\.[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?)*$`)

func (s *Server) registerChrony() {
	tags := []string{"chrony"}
	eng := s.d.Config2

	huma.Register(s.api, huma.Operation{OperationID: "getChronySpec", Method: http.MethodGet, Path: "/chrony/spec",
		Summary: "Every chrony.conf directive with its arguments, options and manual text", Tags: tags},
		func(ctx context.Context, _ *struct{}) (*struct{ Body ChronySpec }, error) {
			if _, err := require(ctx, auth.PermConfigRead); err != nil {
				return nil, err
			}
			sp, err := chronySpec()
			if err != nil {
				return nil, err
			}
			return &struct{ Body ChronySpec }{Body: sp}, nil
		})

	huma.Register(s.api, huma.Operation{OperationID: "getChronyConfig", Method: http.MethodGet, Path: "/chrony/config",
		Summary: "The chrony configuration in chronyd's reading order: every directive line, which one counts, and the draft", Tags: tags},
		func(ctx context.Context, _ *struct{}) (*struct{ Body ChronyConfigView }, error) {
			if _, err := require(ctx, auth.PermConfigRead); err != nil {
				return nil, err
			}
			v, err := s.chronyConfig(ctx)
			if err != nil {
				return nil, err
			}
			return &struct{ Body ChronyConfigView }{Body: v}, nil
		})

	huma.Register(s.api, huma.Operation{OperationID: "changeChronyConfig", Method: http.MethodPost, Path: "/chrony/config/changes",
		Summary: "Change, add, remove, enable or disable directive lines in the draft", Tags: tags,
		Description: "Each new line is checked field by field (422 names the field); a line that changed meanwhile is a 409. " +
			"A set edits the line where it is (a hand-edited file keeps its shape); new lines go to EasyOpen5GS's own files; " +
			"removing a line of a file EasyOpen5GS doesn't own comments it out. Review and apply the draft with the configuration " +
			"editor (chronyd checks the staged files first)."},
		func(ctx context.Context, in *struct{ Body ChronyChangesRequest }) (*struct{ Body ChronyConfigView }, error) {
			p, err := require(ctx, auth.PermConfigWrite)
			if err != nil {
				return nil, err
			}
			release, err := eng.Reserve(chronyComponent)
			if err != nil {
				return nil, huma.Error409Conflict(err.Error())
			}
			files, _, err := s.chronyFiles(ctx)
			if err != nil {
				release()
				return nil, err
			}
			out, err := chronyconf.Apply(files, in.Body.Changes)
			var ce *chronyconf.ChangeError
			switch {
			case errors.As(err, &ce):
				release()
				var details []error
				for _, fe := range ce.Errors {
					details = append(details, &huma.ErrorDetail{Location: fmt.Sprintf("body.changes[%d].value.%s", ce.Index, fe.Field), Message: fe.Message})
				}
				return nil, huma.Error422UnprocessableEntity(err.Error(), details...)
			case errors.Is(err, chronyconf.ErrConflict):
				release()
				return nil, huma.Error409Conflict(err.Error())
			case err != nil:
				release()
				return nil, huma.Error422UnprocessableEntity(err.Error())
			}
			var changed []string
			for _, path := range sortedKeys(out) {
				if out[path] == files[path] {
					continue
				}
				if err := eng.PutDraftFile(ctx, chronyComponent, path, out[path], p.UserID); err != nil {
					release()
					return nil, s.configErr(err)
				}
				changed = append(changed, path)
			}
			release()
			var lines []string
			for _, c := range in.Body.Changes {
				l := c.Op
				if c.Value != nil {
					if r, err := chronyconf.Render(*c.Value); err == nil {
						l += " " + r
					}
				} else if c.Expect != "" {
					l += " " + c.Expect
				}
				lines = append(lines, l)
			}
			s.auditWrite(ctx, audit.Entry{Action: "config.draft", TargetType: "component", TargetID: chronyComponent, Result: audit.ResultSuccess,
				Details: map[string]any{"via": "chrony page", "changes": lines, "files": changed}})
			v, err := s.chronyConfig(ctx)
			if err != nil {
				return nil, err
			}
			return &struct{ Body ChronyConfigView }{Body: v}, nil
		})

	huma.Register(s.api, huma.Operation{OperationID: "getChronyStatus", Method: http.MethodGet, Path: "/chrony/status",
		Summary: "chronyc's view: tracking, sources, source statistics, NTP clients (the base stations) and server statistics", Tags: tags},
		func(ctx context.Context, _ *struct{}) (*struct{ Body agentapi.ChronyStatus }, error) {
			if _, err := require(ctx, auth.PermSystemRead); err != nil {
				return nil, err
			}
			st, err := s.d.Agent.ChronyStatus(ctx)
			if err != nil {
				return nil, s.agentErr(err)
			}
			return &struct{ Body agentapi.ChronyStatus }{Body: *st}, nil
		})

	huma.Register(s.api, huma.Operation{OperationID: "listNTSCerts", Method: http.MethodGet, Path: "/chrony/nts",
		Summary: "The NTS server certificates in /etc/chrony/nts", Tags: tags},
		func(ctx context.Context, _ *struct{}) (*struct{ Body []agentapi.NTSCert }, error) {
			if _, err := require(ctx, auth.PermConfigRead); err != nil {
				return nil, err
			}
			cs, err := s.d.Agent.NTSCerts(ctx)
			if err != nil {
				return nil, s.agentErr(err)
			}
			if cs == nil {
				cs = []agentapi.NTSCert{}
			}
			return &struct{ Body []agentapi.NTSCert }{Body: cs}, nil
		})

	huma.Register(s.api, huma.Operation{OperationID: "uploadNTSCert", Method: http.MethodPost, Path: "/chrony/nts",
		Summary: "Install an NTS server certificate (PEM chain) and its key", Tags: tags,
		Description: "The pair must match, be valid now and name the server (SANs). The key is readable by chronyd only."},
		func(ctx context.Context, in *struct{ Body agentapi.NTSCertRequest }) (*struct{ Body agentapi.NTSCert }, error) {
			if _, err := require(ctx, auth.PermConfigAdvanced); err != nil {
				return nil, err
			}
			c, err := s.d.Agent.NTSCertInstall(ctx, in.Body)
			s.auditNTS(ctx, "chrony.nts.upload", in.Body.Name, err)
			if err != nil {
				return nil, s.ntsErr(err)
			}
			return &struct{ Body agentapi.NTSCert }{Body: *c}, nil
		})

	huma.Register(s.api, huma.Operation{OperationID: "issueNTSCert", Method: http.MethodPost, Path: "/chrony/nts/issue",
		Summary: "Issue an NTS server certificate from the appliance CA and install it", Tags: tags,
		Description: "Clients must trust the appliance CA (Settings → HTTPS certificate offers it for download)."},
		func(ctx context.Context, in *struct{ Body NTSIssueRequest }) (*struct{ Body agentapi.NTSCert }, error) {
			if _, err := require(ctx, auth.PermConfigWrite); err != nil {
				return nil, err
			}
			if s.d.TLS == nil {
				return nil, huma.Error503ServiceUnavailable("the appliance CA is not available")
			}
			var ips []net.IP
			for _, a := range in.Body.IPs {
				ip := net.ParseIP(strings.TrimSpace(a))
				if ip == nil {
					return nil, huma.Error422UnprocessableEntity(fmt.Sprintf("%q is not an IP address", a))
				}
				ips = append(ips, ip)
			}
			var names []string
			for _, n := range in.Body.DNSNames {
				n = strings.TrimSpace(n)
				if !dnsNameRe.MatchString(n) {
					return nil, huma.Error422UnprocessableEntity(fmt.Sprintf("%q is not a DNS name", n))
				}
				names = append(names, n)
			}
			chain, key, err := s.d.TLS.IssueLeaf(names, ips)
			if err != nil {
				return nil, huma.Error422UnprocessableEntity(err.Error())
			}
			c, err := s.d.Agent.NTSCertInstall(ctx, agentapi.NTSCertRequest{Name: in.Body.Name, Cert: string(chain), Key: string(key)})
			s.auditNTS(ctx, "chrony.nts.issue", in.Body.Name, err)
			if err != nil {
				return nil, s.ntsErr(err)
			}
			return &struct{ Body agentapi.NTSCert }{Body: *c}, nil
		})

	huma.Register(s.api, huma.Operation{OperationID: "removeNTSCert", Method: http.MethodDelete, Path: "/chrony/nts/{name}",
		Summary: "Remove an NTS server certificate and its key (refused while a chrony line names them)", Tags: tags, DefaultStatus: http.StatusNoContent},
		func(ctx context.Context, in *struct {
			Name string `path:"name" pattern:"^[a-z0-9][a-z0-9-]{0,31}$"`
		}) (*struct{}, error) {
			if _, err := require(ctx, auth.PermConfigWrite); err != nil {
				return nil, err
			}
			err := s.d.Agent.NTSCertRemove(ctx, in.Name)
			s.auditNTS(ctx, "chrony.nts.remove", in.Name, err)
			if err != nil {
				return nil, s.ntsErr(err)
			}
			return nil, nil
		})
}

func (s *Server) auditNTS(ctx context.Context, action, name string, err error) {
	e := audit.Entry{Action: action, TargetType: "nts-certificate", TargetID: name, Result: audit.ResultSuccess}
	if err != nil {
		e.Result, e.Error = audit.ResultFailure, err.Error()
	}
	s.auditWrite(ctx, e)
}

func (s *Server) ntsErr(err error) error {
	switch {
	case agentapi.IsCode(err, "invalid"):
		return huma.Error422UnprocessableEntity(err.Error())
	case agentapi.IsCode(err, "conflict"):
		return huma.Error409Conflict(err.Error())
	case agentapi.IsCode(err, "not_found"):
		return huma.Error404NotFound(err.Error())
	}
	return s.agentErr(err)
}

// chronyFiles are the chrony component's files as chronyd would read them
// once the draft is applied: the draft's content where it changes a file
// (a file it deletes left out), else the live file. draft lists the files
// the draft changes.
func (s *Server) chronyFiles(ctx context.Context) (files map[string]string, draft []string, err error) {
	files, draft, _, err = s.chronyFilesStale(ctx)
	return files, draft, err
}

// chronyFilesStale is chronyFiles with the draft files that clash with a
// hand edit of their live file (the engine merges the others onto it).
func (s *Server) chronyFilesStale(ctx context.Context) (files map[string]string, draft, stale []string, err error) {
	eng := s.d.Config2
	mfs, err := eng.Files(ctx, chronyComponent)
	if err != nil {
		return nil, nil, nil, s.configErr(err)
	}
	d, err := eng.GetDraft(ctx, chronyComponent)
	if err != nil {
		return nil, nil, nil, s.configErr(err)
	}
	files = map[string]string{}
	stale = []string{}
	for _, mf := range mfs {
		if mf.DraftStale {
			stale = append(stale, mf.Path)
		}
		if !mf.Exists {
			continue // created by the draft: its content is below
		}
		fc, err := eng.File(ctx, chronyComponent, mf.Path)
		if err != nil {
			return nil, nil, nil, s.configErr(err)
		}
		files[mf.Path] = fc.Live
	}
	if d != nil {
		for path, df := range d.Files {
			draft = append(draft, path)
			if df.Delete {
				delete(files, path)
				continue
			}
			files[path] = df.Content
		}
	}
	slices.Sort(draft)
	slices.Sort(stale)
	return files, draft, stale, nil
}

func (s *Server) chronyConfig(ctx context.Context) (ChronyConfigView, error) {
	files, draft, stale, err := s.chronyFilesStale(ctx)
	if err != nil {
		return ChronyConfigView{}, err
	}
	v := ChronyConfigView{Config: chronyconf.Read(files), Draft: draft, Stale: stale, NTP: ChronyNTP{File: chronyconf.NTPRoleFile}}
	if v.Draft == nil {
		v.Draft = []string{}
	}
	if s.d.Core != nil {
		if st, err := s.d.Core.Load(ctx); err == nil && st != nil {
			d := st.Site.Clone()
			core.Normalize(&d)
			v.NTP.Draft, v.NTP.Mode = core.NTPServiceAddress(d), d.Network.Mode
			if st.Applied != nil {
				a := st.Applied.Clone()
				core.Normalize(&a)
				v.NTP.Address, v.NTP.Mode = core.NTPServiceAddress(a), a.Network.Mode
			}
		}
	}
	return v, nil
}

// chronySpec merges the directive table with the catalog's manual text.
func chronySpec() (ChronySpec, error) {
	cat, err := catalog.Default()
	if err != nil {
		return ChronySpec{}, err
	}
	sp := ChronySpec{Groups: chronyconf.Groups, OwnSources: chronyconf.OwnSources, OwnConf: chronyconf.OwnConf,
		NTPRoleFile: chronyconf.NTPRoleFile, NTSDir: chronyconf.NTSDir, Directives: []ChronyDirectiveDoc{}}
	docs := map[string]catalog.Entry{}
	if p := cat.Project(catalog.Chrony); p != nil {
		for _, e := range p.Entries {
			docs[e.Name] = e
			if sp.Version == "" {
				if _, v, ok := strings.Cut(e.Source, "chrony "); ok {
					sp.Version, _, _ = strings.Cut(v, " ")
				}
			}
		}
	}
	for _, d := range chronyconf.Directives() {
		// The directive's own text; options it shares with another
		// directive (pool and peer take server's) come from that one.
		name := d.Name
		if d.Alias != "" {
			name = d.Alias
		}
		e, ok := docs[name]
		if !ok && d.DocsFrom != "" {
			e = docs[d.DocsFrom]
		}
		dd := ChronyDirectiveDoc{Directive: d, Description: e.Description, URL: e.URL, Docs: slices.Clone(e.Options)}
		if d.DocsFrom != "" {
			for _, o := range docs[d.DocsFrom].Options {
				if !slices.ContainsFunc(dd.Docs, func(x catalog.Option) bool { return x.Name == o.Name }) {
					dd.Docs = append(dd.Docs, o)
				}
			}
		}
		dd.Intro, dd.Syntax = splitManual(e.Description)
		if dd.Description == "" && d.Obsolete != "" {
			// Gone from the manual: what chronyd does with it.
			dd.Description, dd.Intro = d.Obsolete, d.Obsolete
		}
		if dd.Docs == nil {
			dd.Docs = []catalog.Option{}
		}
		sp.Directives = append(sp.Directives, dd)
	}
	return sp, nil
}

// splitManual cuts a directive's manual text into the introduction (before
// its option list) and the syntax line.
func splitManual(desc string) (intro, syntax string) {
	intro = desc
	if i := strings.LastIndex(intro, "\nSyntax: "); i >= 0 {
		syntax = strings.TrimSpace(intro[i+len("\nSyntax: "):])
		intro = intro[:i]
	} else if strings.HasPrefix(intro, "Syntax: ") {
		return "", strings.TrimSpace(strings.TrimPrefix(intro, "Syntax: "))
	}
	if i := strings.Index(intro, "\n\n• "); i >= 0 {
		intro = intro[:i]
	}
	return strings.TrimSpace(intro), syntax
}

func sortedKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}
