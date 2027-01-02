package provision

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"sort"

	"github.com/Easy5GCore/EasyOpen5GS/internal/configengine"
	"github.com/Easy5GCore/EasyOpen5GS/internal/network"
)

// Rendered-file states: how the live file stands against the rendering of
// the plan in force.
const (
	// RenderedInSync: the live file is what the plan renders.
	RenderedInSync = "in_sync"
	// RenderedHandEdited: the live file holds a hand edit; the next
	// deployment keeps it (or merges it into the new rendering).
	RenderedHandEdited = "hand_edited"
	// RenderedConflict: a hand edit and the rendering changed the same
	// lines; a deployment refuses until the file is fixed.
	RenderedConflict = "conflict"
	// RenderedPending: the rendering differs from the live file and no
	// hand edit explains it (the next deployment writes it).
	RenderedPending = "render_pending"
	// RenderedMissing: the file is rendered but not on the host.
	RenderedMissing = "missing"
	// RenderedRemoved: the file is on the host but no longer rendered.
	RenderedRemoved = "removed"
)

// RenderedFile is one file the plan in force renders, read only. Secret
// values are replaced by placeholders in both texts.
type RenderedFile struct {
	Path      string `json:"path" example:"/etc/open5gs/upf.yaml"`
	Component string `json:"component,omitempty" required:"false" doc:"The configuration-engine component the file belongs to (empty: a host file the engine does not manage)" example:"upf"`
	Kind      string `json:"kind" enum:"core,network" doc:"core: a service or host file of the plan; network: a file of the host network (networkd, firewall, FRR, sysctl, hosts)"`
	Language  string `json:"language" example:"yaml"`
	State     string `json:"state" enum:"in_sync,hand_edited,conflict,render_pending,missing,removed" doc:"The live file against the rendering"`
	// Drift is true for every state but in_sync.
	Drift          bool     `json:"drift"`
	RenderedSHA256 string   `json:"rendered_sha256" doc:"sha256 of the rendering as masked here"`
	LiveSHA256     string   `json:"live_sha256" required:"false" doc:"sha256 of the live file as masked here (empty: absent)"`
	LiveExists     bool     `json:"live_exists"`
	Size           int      `json:"size" doc:"Bytes of the rendering"`
	Rendered       *string  `json:"rendered,omitempty" required:"false" doc:"The rendering (secrets masked); absent with hashes_only"`
	Live           *string  `json:"live,omitempty" required:"false" doc:"The live file (secrets masked); absent with hashes_only"`
	Conflicts      []string `json:"conflicts,omitempty" required:"false"`
	Notes          []string `json:"notes,omitempty" required:"false"`
	// Writable says how the file can be changed: the draft of its component
	// ("component_draft", Advanced mode), the plan ("plan": change the
	// settings and deploy) or not at all by hand ("read_only").
	Edit string `json:"edit" enum:"component_draft,plan,read_only" doc:"How an admin changes this file"`
}

// RenderedView is the plan in force as files.
type RenderedView struct {
	// Deployed is false before the first deployment: there is no plan in
	// force and no files.
	Deployed bool           `json:"deployed"`
	Files    []RenderedFile `json:"files"`
}

func sha(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

// Rendered renders the plan in force (nothing is written) and sets each
// file against the live one. It is the read-only "rendered components"
// view of every file the core owns, including those that are not
// configuration-engine components (sysctl, networkd, firewall, FRR, hosts).
func (p *Provisioner) Rendered(ctx context.Context, admin network.Admin, content bool) (*RenderedView, error) {
	st, _, err := p.load(ctx)
	if err != nil {
		return nil, err
	}
	return p.renderedFrom(ctx, st, admin, content)
}

// renderedFrom is Rendered for a loaded state.
func (p *Provisioner) renderedFrom(ctx context.Context, st stored, admin network.Admin, content bool) (*RenderedView, error) {
	out := &RenderedView{Files: []RenderedFile{}}
	if st.Applied == nil || !st.Deployed {
		return out, nil
	}
	out.Deployed = true
	pl, err := p.plan(ctx, st.Applied.Clone(), st, admin)
	if err != nil {
		return nil, err
	}
	add := func(pf PreviewFile, kind string) {
		comp := component(pf.Path)
		// A kept or merged hand edit is in pf.Modified; the rendering
		// itself is what mergeEdits recorded.
		if r, ok := pl.rendered[pf.Path]; ok && kind == "core" {
			pf.Modified = r
		}
		rf := RenderedFile{Path: pf.Path, Component: comp, Kind: kind, Language: pf.Language, Conflicts: pf.Conflicts, Notes: pf.Notes}
		rendered, _ := configengine.Mask(comp, pf.Path, pf.Modified)
		live, _ := configengine.Mask(comp, pf.Path, pf.Original)
		rf.RenderedSHA256, rf.Size = sha(rendered), len(pf.Modified)
		rf.LiveExists = pf.Status != StatusNew
		if rf.LiveExists {
			rf.LiveSHA256 = sha(live)
		}
		rf.State = renderedState(pf)
		rf.Drift = rf.State != RenderedInSync
		switch {
		case comp != "":
			rf.Edit = "component_draft"
		case kind == "network":
			rf.Edit = "plan"
		default:
			rf.Edit = "read_only"
		}
		if content {
			rf.Rendered, rf.Live = &rendered, &live
		}
		out.Files = append(out.Files, rf)
	}
	for _, f := range pl.preview.Files {
		add(f, "core")
	}
	for _, f := range pl.preview.Network.Files {
		add(f, "network")
	}
	sort.Slice(out.Files, func(i, j int) bool { return out.Files[i].Path < out.Files[j].Path })
	return out, nil
}

// renderedState is the state of a previewed file.
func renderedState(pf PreviewFile) string {
	switch {
	case pf.Status == StatusNew:
		return RenderedMissing
	case pf.Status == StatusDelete:
		return RenderedRemoved
	case pf.Edits == EditsConflict:
		return RenderedConflict
	case pf.Edits == EditsKept || pf.Edits == EditsMerged:
		return RenderedHandEdited
	case pf.Status == StatusUnchanged:
		return RenderedInSync
	}
	return RenderedPending
}
