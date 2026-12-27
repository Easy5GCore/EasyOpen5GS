package api

import (
	"context"
	"net/http"
	"sort"

	"github.com/danielgtaylor/huma/v2"

	"github.com/Easy5GCore/EasyOpen5GS/internal/auth"
	"github.com/Easy5GCore/EasyOpen5GS/internal/osnode"
	"github.com/Easy5GCore/EasyOpen5GS/internal/provision"
)

// ConfigOverride is one thing an admin added on top of the plan's own
// rendering (Advanced mode and hand edits), read only here: the change goes
// through the operations in edit_via, which keep the draft, review and
// deploy flow (hand edits always win, drafts rebase, deploys merge).
type ConfigOverride struct {
	Kind        string   `json:"kind" enum:"component_draft,hand_edit,sysctl,routing_advanced" doc:"component_draft: an open Advanced-mode draft of a component; hand_edit: a live file edited by hand (a deployment keeps it); sysctl: the operator's kernel parameters; routing_advanced: the extra FRR lines of the network model"`
	Target      string   `json:"target" doc:"The component, file or setting the override is on"`
	Files       []string `json:"files,omitempty" required:"false"`
	Summary     string   `json:"summary"`
	Stale       bool     `json:"stale,omitempty" required:"false" doc:"A draft file was made against an older live file (rebase or discard)"`
	EditVia     []string `json:"edit_via" doc:"Operation ids that create, change or delete this override"`
	ReadOnly    bool     `json:"read_only" doc:"True: this node cannot change it through the API at all"`
	ReadOnlyWhy string   `json:"read_only_why,omitempty" required:"false"`
}

// renderedCore is the provisioner that renders the plan in force: the
// node's own, or on a standby the read-only one over the replica
// (Deps.StandbyCore). Nil when there is none.
func (s *Server) renderedCore(ctx context.Context) *provision.Provisioner {
	if s.d.Core != nil {
		return s.d.Core
	}
	if s.standby && s.d.StandbyCore != nil {
		p, err := s.d.StandbyCore(ctx)
		if err != nil {
			s.d.Log.Warn("standby provisioner", "err", err)
			return nil
		}
		return p
	}
	return nil
}

func (s *Server) registerRendered() {
	tags := []string{"config"}

	type listIn struct {
		HashesOnly bool `query:"hashes_only" doc:"Leave out the rendered and live texts: hashes and states only"`
	}
	huma.Register(s.api, huma.Operation{OperationID: "listRenderedFiles", Method: http.MethodGet, Path: "/config/rendered", Tags: tags,
		Summary: "Every file the plan in force renders, read only, against the live file",
		Description: "Renders the plan in force (nothing is written) and sets each file against the live one: content (secrets masked), " +
			"sha256 of both, and the state (in_sync, hand_edited, conflict, render_pending, missing, removed). It includes the files the " +
			"configuration engine does not manage as components (host network, firewall, FRR, sysctl, hosts). Works on a standby with the owner token. Needs config.read."},
		func(ctx context.Context, in *listIn) (*struct{ Body provision.RenderedView }, error) {
			if _, err := require(ctx, auth.PermConfigRead); err != nil {
				return nil, err
			}
			p := s.renderedCore(ctx)
			if p == nil {
				return nil, s.coreUnavailable()
			}
			v, err := p.Rendered(ctx, adminOf(ctx), !in.HashesOnly)
			if err != nil {
				return nil, s.coreErr(err)
			}
			return &struct{ Body provision.RenderedView }{Body: *v}, nil
		})

	type fileIn struct {
		Path string `query:"path" required:"true" doc:"Absolute path of a rendered file"`
	}
	huma.Register(s.api, huma.Operation{OperationID: "getRenderedFile", Method: http.MethodGet, Path: "/config/rendered/file", Tags: tags,
		Summary:     "One rendered file with its text and the live text",
		Description: "404 when the plan in force does not render that path. Works on a standby with the owner token. Needs config.read."},
		func(ctx context.Context, in *fileIn) (*struct{ Body provision.RenderedFile }, error) {
			if _, err := require(ctx, auth.PermConfigRead); err != nil {
				return nil, err
			}
			p := s.renderedCore(ctx)
			if p == nil {
				return nil, s.coreUnavailable()
			}
			v, err := p.Rendered(ctx, adminOf(ctx), true)
			if err != nil {
				return nil, s.coreErr(err)
			}
			for _, f := range v.Files {
				if f.Path == in.Path {
					return &struct{ Body provision.RenderedFile }{Body: f}, nil
				}
			}
			return nil, huma.Error404NotFound("the plan in force does not render " + in.Path)
		})

	huma.Register(s.api, huma.Operation{OperationID: "listConfigOverrides", Method: http.MethodGet, Path: "/config/overrides", Tags: tags,
		Summary: "What an admin added on top of the rendering: Advanced drafts, hand edits, sysctl, extra FRR lines",
		Description: "Read only. Each entry names the operations that create, change or delete it (the existing draft, review and deploy flow; " +
			"nothing here bypasses it). Works on a standby with the owner token (open drafts are the active node's, so they are absent there). Needs config.read."},
		func(ctx context.Context, _ *struct{}) (*struct{ Body []ConfigOverride }, error) {
			if _, err := require(ctx, auth.PermConfigRead); err != nil {
				return nil, err
			}
			out := []ConfigOverride{}
			if !s.standby && s.d.Config2 != nil {
				if drafts, err := s.d.Config2.OpenDrafts(ctx); err == nil {
					for _, d := range drafts {
						o := ConfigOverride{Kind: "component_draft", Target: d.Component, Summary: d.Title + ": an open draft",
							EditVia: []string{"putDraftFile", "changeSettings", "discardDraft", "rebaseDraft", "applyDraft"}}
						for _, f := range d.Files {
							o.Files = append(o.Files, f.Path)
							o.Stale = o.Stale || f.Stale
						}
						out = append(out, o)
					}
				}
			}
			if p := s.renderedCore(ctx); p != nil {
				if v, err := p.Rendered(ctx, adminOf(ctx), false); err == nil {
					for _, f := range v.Files {
						if f.State == provision.RenderedHandEdited || f.State == provision.RenderedConflict {
							o := ConfigOverride{Kind: "hand_edit", Target: f.Path, Files: []string{f.Path},
								Summary: "The live file holds a hand edit (" + f.State + "); a deployment keeps it"}
							if f.Component != "" {
								o.EditVia = []string{"putDraftFile", "applyDraft"}
							} else {
								o.ReadOnly, o.ReadOnlyWhy = true, "a host file: it is rendered from the plan; change the plan or the Advanced snippet"
								o.EditVia = []string{}
							}
							out = append(out, o)
						}
					}
				}
			}
			if s.d.OSNode != nil {
				var a osnode.SysctlArgs
				if _, err := s.d.OSNode.Env.Load("sysctl", &a); err == nil && len(a.Values) > 0 {
					keys := make([]string, 0, len(a.Values))
					for k := range a.Values {
						keys = append(keys, k)
					}
					sort.Strings(keys)
					out = append(out, ConfigOverride{Kind: "sysctl", Target: "sysctl", Summary: "Kernel parameters: " + joinMax(keys, 8),
						EditVia: []string{"putSysctl"}})
				}
			}
			if s.d.Network != nil {
				if m, err := s.d.Network.Current(ctx); err == nil && m.Routing != nil && len(m.Routing.AdvancedLines()) > 0 {
					out = append(out, ConfigOverride{Kind: "routing_advanced", Target: "network.routing.advanced",
						Summary: "Extra FRR lines appended last", EditVia: []string{"previewNetwork", "applyNetwork"}})
				}
			}
			return &struct{ Body []ConfigOverride }{Body: out}, nil
		})
}

func joinMax(s []string, n int) string {
	if len(s) > n {
		s = append(append([]string{}, s[:n]...), "...")
	}
	r := ""
	for i, x := range s {
		if i > 0 {
			r += ", "
		}
		r += x
	}
	return r
}
